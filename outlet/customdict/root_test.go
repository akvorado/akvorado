// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package customdict

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"akvorado/common/daemon"
	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/common/schema"
)

func newSchema(t *testing.T, dicts map[string]schema.CustomDict) *schema.Component {
	t.Helper()
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = dicts
	sch, err := schema.New(config)
	if err != nil {
		t.Fatalf("schema.New() error:\n%+v", err)
	}
	return sch
}

func columnKey(t *testing.T, sch *schema.Component, name string) schema.ColumnKey {
	t.Helper()
	column, ok := sch.LookupColumnByName(name)
	if !ok {
		t.Fatalf("LookupColumnByName(%q) not found", name)
	}
	return column.Key
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error:\n%+v", err)
	}
}

func TestEnrich(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "ips.csv"), `addr,role,unused
2001:db8::1,router,a
192.0.2.1,server,b
`)
	writeFile(t, filepath.Join(dir, "interfaces.csv"), `agent,interface,information,bandwidth
192.0.2.142,Gi0/0/0/1,transit,100
::ffff:192.0.2.142,Gi0/0/0/2,,10
`)
	writeFile(t, filepath.Join(dir, "nets.csv"), `net,site
192.0.2.0/24,paris
192.0.2.128/25,lyon
2001:db8::/32,berlin
`)
	writeFile(t, filepath.Join(dir, "boundaries.csv"), `boundary,label
external,outside
`)
	writeFile(t, filepath.Join(dir, "asns.csv"), `asn,owner
65000,me
`)
	sch := newSchema(t, map[string]schema.CustomDict{
		"ips": {
			Keys:       []schema.CustomDictKey{{Name: "addr"}},
			Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String", Label: "IPRole", Default: "unknown"}},
			Source:     filepath.Join(dir, "ips.csv"),
			Dimensions: []string{"SrcAddr", "DstAddr"},
		},
		"interfaces": {
			Keys: []schema.CustomDictKey{
				{Name: "agent", MatchDimension: "ExporterAddress"},
				{Name: "interface", MatchDimensionSuffix: "Name"},
			},
			Attributes: []schema.CustomDictAttribute{
				{Name: "information", Type: "String"},
				{Name: "bandwidth", Type: "UInt32", Default: "1"},
			},
			Source:     filepath.Join(dir, "interfaces.csv"),
			Dimensions: []string{"InIf", "OutIf"},
		},
		"nets": {
			Keys:       []schema.CustomDictKey{{Name: "net"}},
			Attributes: []schema.CustomDictAttribute{{Name: "site", Type: "String"}},
			Source:     filepath.Join(dir, "nets.csv"),
			Dimensions: []string{"SrcAddr", "DstAddr"},
		},
		"boundaries": {
			Keys:       []schema.CustomDictKey{{Name: "boundary"}},
			Attributes: []schema.CustomDictAttribute{{Name: "label", Type: "String"}},
			Source:     filepath.Join(dir, "boundaries.csv"),
			Dimensions: []string{"InIfBoundary", "OutIfBoundary"},
		},
		"asns": {
			Keys:       []schema.CustomDictKey{{Name: "asn"}},
			Attributes: []schema.CustomDictAttribute{{Name: "owner", Type: "String"}},
			Source:     filepath.Join(dir, "asns.csv"),
			Dimensions: []string{"SrcAS", "DstAS"},
		},
	})
	r := reporter.NewMock(t)
	c, err := New(r, Dependencies{Daemon: daemon.NewMock(t), Schema: sch})
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}
	helpers.StartStop(t, c)

	k := func(name string) schema.ColumnKey { return columnKey(t, sch, name) }
	bf := sch.NewFlowMessage()
	var buf []byte

	t.Run("direct", func(t *testing.T) {
		bf.ExporterAddress = netip.MustParseAddr("::ffff:192.0.2.142")
		bf.SrcAddr = netip.MustParseAddr("2001:db8::1")
		bf.DstAddr = netip.MustParseAddr("::ffff:192.0.2.200")
		bf.SrcAS = 65000
		bf.AppendString(schema.ColumnInIfName, "Gi0/0/0/1")
		bf.AppendString(schema.ColumnOutIfName, "Gi0/0/0/2")
		bf.AppendUint(schema.ColumnInIfBoundary, uint64(schema.InterfaceBoundaryExternal))
		bf.AppendUint(schema.ColumnOutIfBoundary, uint64(schema.InterfaceBoundaryInternal))
		buf = c.Enrich(bf, buf)
		got := bf.OtherColumns
		expected := map[schema.ColumnKey]any{
			schema.ColumnInIfName:      "Gi0/0/0/1",
			schema.ColumnOutIfName:     "Gi0/0/0/2",
			schema.ColumnInIfBoundary:  uint8(schema.InterfaceBoundaryExternal),
			schema.ColumnOutIfBoundary: uint8(schema.InterfaceBoundaryInternal),
			k("SrcAddrIPRole"):         "router",
			k("DstAddrIPRole"):         "unknown",
			k("InIfInformation"):       "transit",
			k("InIfBandwidth"):         uint32(100),
			k("OutIfBandwidth"):        uint32(10),
			k("SrcAddrSite"):           "berlin",
			k("DstAddrSite"):           "lyon",
			k("InIfBoundaryLabel"):     "outside",
			k("SrcASOwner"):            "me",
		}
		if diff := helpers.Diff(got, expected); diff != "" {
			t.Fatalf("Enrich() (-got, +want):\n%s", diff)
		}
		bf.Finalize()
	})

	t.Run("reversed", func(t *testing.T) {
		bf.ExporterAddress = netip.MustParseAddr("::ffff:192.0.2.142")
		// Like the reverse direction of a biflow: logical source is stored as
		// destination
		bf.Reverse()
		bf.SrcAddr = netip.MustParseAddr("::ffff:192.0.2.1")
		bf.DstAddr = netip.MustParseAddr("::ffff:198.51.100.1")
		bf.Reverse()
		buf = c.Enrich(bf, buf)
		got := bf.OtherColumns
		expected := map[schema.ColumnKey]any{
			k("SrcAddrIPRole"):  "unknown",
			k("DstAddrIPRole"):  "server",
			k("DstAddrSite"):    "paris",
			k("InIfBandwidth"):  uint32(1),
			k("OutIfBandwidth"): uint32(1),
		}
		if diff := helpers.Diff(got, expected); diff != "" {
			t.Fatalf("Enrich() (-got, +want):\n%s", diff)
		}
		bf.Finalize()
	})

	gotMetrics := r.GetMetrics("akvorado_outlet_customdict_", "entries")
	expectedMetrics := map[string]string{
		`entries{dictionary="asns"}`:       "1",
		`entries{dictionary="boundaries"}`: "1",
		`entries{dictionary="interfaces"}`: "2",
		`entries{dictionary="ips"}`:        "2",
		`entries{dictionary="nets"}`:       "3",
	}
	if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
		t.Fatalf("Metrics (-got, +want):\n%s", diff)
	}
}

// replaceFile atomically replaces the content of a file.
func replaceFile(t *testing.T, path, content string) {
	t.Helper()
	tmp := filepath.Join(filepath.Dir(path), "tmp")
	writeFile(t, tmp, content)
	if err := os.Rename(tmp, path); err != nil {
		t.Fatalf("Rename() error:\n%+v", err)
	}
}

// waitForMetrics polls the metrics until they match the expected ones.
// Dictionaries are reloaded from a file watcher, so we don't know when this
// happens.
func waitForMetrics(t *testing.T, r *reporter.Reporter, expected map[string]string) {
	t.Helper()
	var diff string
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		diff = helpers.Diff(r.GetMetrics("akvorado_outlet_customdict_"), expected)
		if diff == "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("Metrics (-got, +want):\n%s", diff)
}

func TestReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ips.csv")
	writeFile(t, path, "addr,role\n2001:db8::1,router\n")
	sch := newSchema(t, map[string]schema.CustomDict{
		"ips": {
			Keys:       []schema.CustomDictKey{{Name: "addr"}},
			Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
			Source:     path,
			Dimensions: []string{"SrcAddr"},
		},
	})
	r := reporter.NewMock(t)
	c, err := New(r, Dependencies{Daemon: daemon.NewMock(t), Schema: sch})
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}
	helpers.StartStop(t, c)
	waitForMetrics(t, r, map[string]string{
		`entries{dictionary="ips"}`:       "1",
		`updates_total{dictionary="ips"}`: "1",
	})

	// Modified
	replaceFile(t, path, "addr,role\n2001:db8::1,router\n2001:db8::2,server\n")
	waitForMetrics(t, r, map[string]string{
		`entries{dictionary="ips"}`:       "2",
		`updates_total{dictionary="ips"}`: "2",
	})
	bf := sch.NewFlowMessage()
	bf.SrcAddr = netip.MustParseAddr("2001:db8::2")
	c.Enrich(bf, nil)
	if diff := helpers.Diff(bf.OtherColumns[columnKey(t, sch, "SrcAddrRole")], "server"); diff != "" {
		t.Fatalf("Enrich() (-got, +want):\n%s", diff)
	}

	// Invalid content keeps the previous version
	replaceFile(t, path, "role\nrouter\n")
	waitForMetrics(t, r, map[string]string{
		`entries{dictionary="ips"}`:       "2",
		`updates_total{dictionary="ips"}`: "2",
		`errors_total{dictionary="ips"}`:  "1",
	})
}

func TestStartError(t *testing.T) {
	sch := newSchema(t, map[string]schema.CustomDict{
		"ips": {
			Keys:       []schema.CustomDictKey{{Name: "addr"}},
			Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
			Source:     filepath.Join(t.TempDir(), "missing.csv"),
			Dimensions: []string{"SrcAddr"},
		},
	})
	r := reporter.NewMock(t)
	c, err := New(r, Dependencies{Daemon: daemon.NewMock(t), Schema: sch})
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}
	err = c.Start()
	defer c.Stop()
	if err == nil {
		t.Fatal("Start() did not error")
	}
}

func TestParseDictionary(t *testing.T) {
	stringKey := []schema.CustomDictKey{{Name: "key"}}
	for _, tc := range []struct {
		description string
		config      schema.CustomDict
		keyKinds    []schema.ValueKind
		input       string
		expected    string // error
	}{
		{
			description: "missing key column",
			config: schema.CustomDict{
				Keys:       stringKey,
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueString},
			input:    "value\nfoo\n",
			expected: `missing column "key" for key in CSV header`,
		}, {
			description: "invalid integer",
			config: schema.CustomDict{
				Keys:       stringKey,
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "UInt8"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueString},
			input:    "key,value\nfoo,300\n",
			expected: `line 2: invalid value for attribute "value": strconv.ParseUint: parsing "300": value out of range`,
		}, {
			description: "invalid prefix",
			config: schema.CustomDict{
				Keys:       stringKey,
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueIP},
			input:    "key,value\n192.0.2.0/33,foo\n",
			expected: `line 2: invalid prefix for key "key": netip.ParsePrefix("192.0.2.0/33"): prefix length out of range`,
		}, {
			description: "not an IP address",
			config: schema.CustomDict{
				Keys:       stringKey,
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueIP},
			input:    "key,value\nfoo,bar\n",
			expected: `line 2: invalid prefix for key "key": ParseAddr("foo"): unable to parse IP`,
		}, {
			description: "not an IP address with several keys",
			config: schema.CustomDict{
				Keys: []schema.CustomDictKey{
					{Name: "agent"},
					{Name: "interface"},
				},
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueIP, schema.ValueString},
			input:    "agent,interface,value\nfoo,Gi0/0/0/1,bar\n",
			expected: `line 2: invalid value "foo" for key "agent"`,
		}, {
			description: "invalid integer key",
			config: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "key"}},
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueUint},
			input:    "key,value\nfoo,bar\n",
			expected: `line 2: invalid value "foo" for key "key"`,
		}, {
			description: "empty integer key",
			config: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "key"}},
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueUint},
			input:    "key,value\n,bar\n",
			expected: `line 2: invalid value "" for key "key"`,
		}, {
			description: "missing IP key in a short record",
			config: schema.CustomDict{
				Keys: []schema.CustomDictKey{
					{Name: "interface"},
					{Name: "agent"},
				},
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueString, schema.ValueIP},
			input:    "interface,agent,value\nGi0/0/0/1\n",
			expected: `line 2: invalid value "" for key "agent"`,
		}, {
			description: "empty",
			config: schema.CustomDict{
				Keys:       stringKey,
				Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
			},
			keyKinds: []schema.ValueKind{schema.ValueString},
			input:    "",
			expected: "empty CSV file",
		},
	} {
		t.Run(tc.description, func(t *testing.T) {
			_, err := parseDictionary(tc.config, tc.keyKinds, strings.NewReader(tc.input))
			if err == nil {
				t.Fatal("parseDictionary() did not error")
			}
			if diff := helpers.Diff(err.Error(), tc.expected); diff != "" {
				t.Fatalf("parseDictionary() error (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestParseDictionaryBOM(t *testing.T) {
	config := schema.CustomDict{
		Keys:       []schema.CustomDictKey{{Name: "key"}},
		Attributes: []schema.CustomDictAttribute{{Name: "value", Type: "String"}},
	}
	d, err := parseDictionary(config, []schema.ValueKind{schema.ValueString},
		strings.NewReader("\ufeffkey,value\nfoo,bar\n"))
	if err != nil {
		t.Fatalf("parseDictionary() error:\n%+v", err)
	}
	if diff := helpers.Diff(d.rows, []schema.Value{{Kind: schema.ValueString, String: "bar"}}); diff != "" {
		t.Fatalf("parseDictionary() (-got, +want):\n%s", diff)
	}
}

func init() {
	// Reduce reload delay for faster tests.
	reloadDelay = 10 * time.Millisecond
}
