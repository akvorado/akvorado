// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package customdict

import (
	"encoding/binary"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"strconv"
	"strings"

	"github.com/gaissmai/bart"

	"akvorado/common/helpers"
	"akvorado/common/schema"
)

// dictionary is a loaded custom dictionary.
type dictionary struct {
	config schema.CustomDict
	// keyKinds are the kinds of the columns matched against each key
	keyKinds []schema.ValueKind
	// exact maps encoded keys to row indexes
	exact map[string]int
	// lpm maps prefixes to row indexes, when keys are prefixes
	lpm *bart.Table[int]
	// rows holds the attribute values, len(config.Attributes) for each row
	rows     []schema.Value
	defaults []schema.Value
	size     int
}

// newDictionary builds an empty dictionary. Only the default values are
// available.
func newDictionary(config schema.CustomDict, keyKinds []schema.ValueKind) (*dictionary, error) {
	d := &dictionary{
		config:   config,
		keyKinds: keyKinds,
		defaults: make([]schema.Value, len(config.Attributes)),
	}
	// A single IP key can hold prefixes
	if len(keyKinds) == 1 && keyKinds[0] == schema.ValueIP {
		d.lpm = &bart.Table[int]{}
	} else {
		d.exact = map[string]int{}
	}
	for i, attribute := range config.Attributes {
		v, err := parseAttribute(attribute.Type, attribute.Default)
		if err != nil {
			return nil, fmt.Errorf("invalid default value for attribute %q: %w", attribute.Name, err)
		}
		d.defaults[i] = v
	}
	return d, nil
}

// parseDictionary reads a dictionary from a CSV file with a header.
func parseDictionary(config schema.CustomDict, keyKinds []schema.ValueKind, in io.Reader) (*dictionary, error) {
	d, err := newDictionary(config, keyKinds)
	if err != nil {
		return nil, err
	}
	reader := csv.NewReader(in)
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.ReuseRecord = true
	header, err := reader.Read()
	if errors.Is(err, io.EOF) {
		return nil, errors.New("empty CSV file")
	} else if err != nil {
		return nil, fmt.Errorf("cannot read CSV header: %w", err)
	}
	columns := map[string]int{}
	for i, name := range header {
		if i == 0 {
			// Excel may add a byte order mark
			name = strings.TrimPrefix(name, "\ufeff")
		}
		columns[strings.TrimSpace(name)] = i
	}
	keyColumns := make([]int, len(config.Keys))
	for i, key := range config.Keys {
		index, ok := columns[key.Name]
		if !ok {
			return nil, fmt.Errorf("missing column %q for key in CSV header", key.Name)
		}
		keyColumns[i] = index
	}
	// A missing attribute column gets the default value
	attributeColumns := make([]int, len(config.Attributes))
	for i, attribute := range config.Attributes {
		index, ok := columns[attribute.Name]
		if !ok {
			index = -1
		}
		attributeColumns[i] = index
	}

	var buf []byte
	for row := 0; ; row++ {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("cannot read CSV file: %w", err)
		}
		line, _ := reader.FieldPos(0)
		field := func(index int) string {
			if index < 0 || index >= len(record) {
				return ""
			}
			// Like ClickHouse, ignore spaces around values
			return strings.Trim(record[index], " \t")
		}

		// Attributes
		for i, attribute := range config.Attributes {
			if attributeColumns[i] < 0 {
				d.rows = append(d.rows, d.defaults[i])
				continue
			}
			v, err := parseAttribute(attribute.Type, field(attributeColumns[i]))
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid value for attribute %q: %w", line, attribute.Name, err)
			}
			d.rows = append(d.rows, v)
		}

		// Keys
		if d.lpm != nil {
			prefix, err := helpers.SubnetMapParseKey(field(keyColumns[0]))
			if err != nil {
				return nil, fmt.Errorf("line %d: invalid prefix for key %q: %w", line, config.Keys[0].Name, err)
			}
			d.lpm.Insert(helpers.UnmapPrefix(prefix), row)
			continue
		}
		buf = buf[:0]
		for i, key := range config.Keys {
			raw := field(keyColumns[i])
			v, err := parseValue(d.keyKinds[i], 64, raw)
			// An empty string is a valid key, not an empty integer or IP address
			if err != nil || (raw == "" && d.keyKinds[i] != schema.ValueString) {
				return nil, fmt.Errorf("line %d: invalid value %q for key %q", line, raw, key.Name)
			}
			buf = appendKey(buf, v)
		}
		d.exact[string(buf)] = row
	}
	if d.lpm != nil {
		d.size = d.lpm.Size()
	} else {
		d.size = len(d.exact)
	}
	return d, nil
}

// get returns the attribute values matching the provided flow.
func (d *dictionary) get(bf *schema.FlowMessage, keys []schema.ColumnKey, buf []byte) ([]schema.Value, []byte) {
	row, found := -1, false
	if d.lpm != nil {
		v := bf.Value(keys[0])
		if v.Kind == schema.ValueIP {
			row, found = d.lpm.Lookup(v.IP.Unmap())
		}
	} else {
		buf = buf[:0]
		for _, key := range keys {
			buf = appendKey(buf, bf.Value(key))
		}
		row, found = d.exact[string(buf)]
	}
	if !found {
		return d.defaults, buf
	}
	n := len(d.config.Attributes)
	return d.rows[row*n : (row+1)*n], buf
}

// appendKey appends a key value to buf.
func appendKey(buf []byte, v schema.Value) []byte {
	switch v.Kind {
	case schema.ValueString:
		buf = append(buf, v.String...)
	case schema.ValueUint:
		buf = binary.BigEndian.AppendUint64(buf, v.Uint)
	case schema.ValueIP:
		as16 := v.IP.As16()
		buf = append(buf, as16[:]...)
	}
	// Separator between keys
	return append(buf, 0)
}

// parseAttribute parses the value of an attribute.
func parseAttribute(attributeType, raw string) (schema.Value, error) {
	switch attributeType {
	case "String":
		return parseValue(schema.ValueString, 0, raw)
	case "IPv6":
		return parseValue(schema.ValueIP, 0, raw)
	case "UInt8", "UInt16", "UInt32", "UInt64":
		bits, _ := strconv.Atoi(attributeType[4:])
		return parseValue(schema.ValueUint, bits, raw)
	}
	return schema.Value{}, fmt.Errorf("unknown type %q", attributeType)
}

// parseValue parses a value of the provided kind. An empty value is the zero
// value. For an integer, bits is its size.
func parseValue(kind schema.ValueKind, bits int, raw string) (schema.Value, error) {
	v := schema.Value{Kind: kind}
	switch kind {
	case schema.ValueString:
		v.String = raw
	case schema.ValueUint:
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return v, nil
		}
		u, err := strconv.ParseUint(raw, 10, bits)
		if err != nil {
			return v, err
		}
		v.Uint = u
	case schema.ValueIP:
		raw = strings.TrimSpace(raw)
		if raw == "" {
			v.IP = netip.IPv6Unspecified()
			return v, nil
		}
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			return v, err
		}
		v.IP = helpers.AddrTo6(ip)
	default:
		return v, errors.New("unknown kind")
	}
	return v, nil
}
