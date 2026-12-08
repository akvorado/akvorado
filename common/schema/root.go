// SPDX-FileCopyrightText: 2023 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

// Package schema is an abstraction of the data schema for flows used by
// Akvorado. It is a leaky abstraction as there are multiple parts dependant of
// the subsystem that will use it.
package schema

import (
	"fmt"
	"maps"
	"slices"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// Component represents the schema compomenent.
type Component struct {
	c Configuration

	Schema
}

// New creates a new schema component.
func New(config Configuration) (*Component, error) {
	schema := flows()

	// Build effective indexes: start from defaults, apply user overrides, then remove NoIndexes.
	effective := make(map[ColumnKey]SkipIndexType, len(DefaultIndexes))
	maps.Copy(effective, DefaultIndexes)
	maps.Copy(effective, config.Indexes)
	for _, k := range config.NoIndexes {
		delete(effective, k)
	}
	config.Indexes = effective
	for _, k := range config.Materialize {
		if column, ok := schema.LookupColumnByKey(k); ok {
			if column.ClickHouseAlias != "" {
				column.ClickHouseGenerateFrom = column.ClickHouseAlias
				column.ClickHouseAlias = ""
				column.ClickHouseMaterialized = true
			} else {
				return nil, fmt.Errorf("no alias configured for %s that can be converted to generate", k)
			}

			// In case we have another data type for materialized columns, set it
			if column.ClickHouseMaterializedType != "" {
				column.ClickHouseType = column.ClickHouseMaterializedType
			}
		}
	}
	for _, k := range config.Enabled {
		if column, ok := schema.LookupColumnByKey(k); ok {
			column.Disabled = false
		}
	}
	for _, k := range config.Disabled {
		if column, ok := schema.LookupColumnByKey(k); ok {
			if column.NoDisable {
				return nil, fmt.Errorf("column %q cannot be disabled", k)
			}
			if slices.Contains(schema.clickhousePrimaryKeys, k) {
				return nil, fmt.Errorf("column %q cannot be disabled (primary key)", k)
			}
			column.Disabled = true
		}
	}
	for _, k := range config.Disabled {
		if column, ok := schema.LookupColumnByKey(k); ok {
			for _, depend := range column.Depends {
				if ocolumn, _ := schema.LookupColumnByKey(depend); !ocolumn.Disabled {
					return nil, fmt.Errorf("column %q cannot be disabled without disabling %q", k, depend)
				}
			}
		}
	}
	for _, k := range config.NotMainTableOnly {
		if column, ok := schema.LookupColumnByKey(k); ok {
			column.ClickHouseMainOnly = false
		}
	}
	for _, k := range config.MainTableOnly {
		if column, ok := schema.LookupColumnByKey(k); ok {
			if column.NoDisable {
				return nil, fmt.Errorf("column %q cannot be present on main table only", k)
			}
			if slices.Contains(schema.clickhousePrimaryKeys, k) {
				// Primary keys are part of the sorting key.
				return nil, fmt.Errorf("column %q cannot be present on main table only (primary key)", k)
			}
			column.ClickHouseMainOnly = true
		}
	}

	// Validate skip index columns
	for col := range config.Indexes {
		if int(col) >= len(schema.columnIndex) {
			return nil, fmt.Errorf("schema indexes: unknown column key %d", col)
		}
		if _, ok := schema.LookupColumnByKey(col); !ok {
			return nil, fmt.Errorf("schema indexes: unknown column %q", col)
		}
	}

	// Add new columns from custom dictionaries after the static ones. Their
	// values are provided by the outlet.
	customDictColumns := []Column{}
	type pendingLookup struct {
		dictionary string
		keys       []string
		attributes []ColumnKey
	}
	pendingLookups := []pendingLookup{}
	for _, dname := range slices.Sorted(maps.Keys(config.CustomDictionaries)) {
		v := config.CustomDictionaries[dname]
		for _, d := range v.Dimensions {
			// Check if we can actually create the dictionary (we need to know what to match on)
			if len(v.Keys) == 0 {
				return nil, fmt.Errorf("custom dictionary %s has no keys, this is not supported", dname)
			}
			if len(v.Keys) > 1 {
				// If more than one key is present, every key needs either a MatchDimension or a MatchDimensionSuffix
				for _, kv := range v.Keys {
					if kv.MatchDimension == "" && kv.MatchDimensionSuffix == "" {
						return nil, fmt.Errorf("custom dictionary %s has more than one key, but key %s has neither MatchDimension nor MatchDimensionSuffix set", dname, kv.Name)
					}
				}
			}
			// Find the columns matched against the keys
			matching := []string{}
			for _, kv := range v.Keys {
				switch {
				case kv.MatchDimension != "":
					matching = append(matching, kv.MatchDimension)
				case kv.MatchDimensionSuffix != "":
					// Useful to match a subkey, like both in Src/Dst
					matching = append(matching, fmt.Sprintf("%s%s", d, kv.MatchDimensionSuffix))
				default:
					matching = append(matching, d)
				}
			}

			lookup := pendingLookup{dictionary: dname, keys: matching}
			for _, a := range v.Attributes {
				// Add the dimension combined with capitalizing the name of the dimension field
				l := a.Label
				if l == "" {
					l = cases.Title(language.Und).String(a.Name)
				}
				name := fmt.Sprintf("%s%s", d, l)
				if key, ok := columnNameMap.LoadKey(name); ok && key < ColumnLast {
					return nil, fmt.Errorf("custom dictionary %s cannot use column name %q", dname, name)
				}
				key := ColumnLast + schema.dynamicColumns
				parserType := ""
				switch a.Type {
				case "IPv6":
					parserType = "ip"
				case "String":
					parserType = "string"
				case "UInt8", "UInt16", "UInt32", "UInt64":
					parserType = "uint"
				}
				customDictColumns = append(customDictColumns,
					Column{
						Key:            key,
						Name:           name,
						ParserType:     parserType,
						ClickHouseType: fmt.Sprintf("LowCardinality(%s)", a.Type),
					})
				columnNameMap.Insert(key, name)
				lookup.attributes = append(lookup.attributes, key)
				schema.dynamicColumns++
			}
			pendingLookups = append(pendingLookups, lookup)
		}
	}

	schema.columns = append(schema.columns, customDictColumns...)
	schema = schema.finalize()

	// The outlet can only match columns it provides itself
	schema.customDictKeyKinds = map[string][]ValueKind{}
	for dname, v := range config.CustomDictionaries {
		schema.customDictKeyKinds[dname] = make([]ValueKind, len(v.Keys))
	}
	for _, lookup := range pendingLookups {
		resolved := CustomDictLookup{
			Dictionary: lookup.dictionary,
			Attributes: lookup.attributes,
		}
		for i, name := range lookup.keys {
			column, ok := schema.LookupColumnByName(name)
			kind := ValueNone
			if ok {
				kind = column.ValueKind
			}
			if !ok || column.Disabled || column.Key >= ColumnLast || !column.shouldProvideValue() || kind == ValueNone {
				return nil, fmt.Errorf("custom dictionary %s cannot match column %q", lookup.dictionary, name)
			}
			kinds := schema.customDictKeyKinds[lookup.dictionary]
			if kinds[i] != ValueNone && kinds[i] != kind {
				return nil, fmt.Errorf("custom dictionary %s cannot match columns of different types with key %q",
					lookup.dictionary, config.CustomDictionaries[lookup.dictionary].Keys[i].Name)
			}
			kinds[i] = kind
			resolved.Keys = append(resolved.Keys, column.Key)
		}
		schema.customDictLookups = append(schema.customDictLookups, resolved)
	}

	return &Component{
		c:      config,
		Schema: schema,
	}, nil
}
