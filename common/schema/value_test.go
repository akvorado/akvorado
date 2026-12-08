// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema

import (
	"net/netip"
	"testing"

	"akvorado/common/helpers"
)

func TestValue(t *testing.T) {
	config := DefaultConfiguration()
	config.CustomDictionaries = map[string]CustomDict{
		"test": {
			Keys: []CustomDictKey{{Name: "addr"}},
			Attributes: []CustomDictAttribute{
				{Name: "number", Type: "UInt32"},
				{Name: "name", Type: "String"},
				{Name: "ip", Type: "IPv6"},
			},
			Source:     "test.csv",
			Dimensions: []string{"SrcAddr"},
		},
	}
	c, err := New(config)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}
	c.EnableAllColumns()
	key := func(name string) ColumnKey {
		column, ok := c.LookupColumnByName(name)
		if !ok {
			t.Fatalf("LookupColumnByName(%q) not found", name)
		}
		return column.Key
	}

	bf := c.NewFlowMessage()
	bf.TimeReceived = 1000
	bf.SamplingRate = 100
	bf.ExporterAddress = netip.MustParseAddr("::ffff:192.0.2.1")
	bf.SrcAS = 65000
	bf.SrcAddr = netip.MustParseAddr("2001:db8::1")
	bf.AppendUint(ColumnBytes, 1500)
	bf.AppendUint(ColumnSrcPort, 443)
	bf.AppendUint(ColumnIPTTL, 64)
	bf.AppendString(ColumnExporterName, "router1")
	bf.AppendString(ColumnSrcCountry, "FR")
	bf.AppendUint(ColumnInIfBoundary, uint64(InterfaceBoundaryExternal))
	bf.AppendIPv6(ColumnSrcAddrNAT, netip.MustParseAddr("::ffff:198.51.100.1"))
	bf.AppendUint(key("SrcAddrNumber"), 42)
	bf.AppendString(key("SrcAddrName"), "server")
	bf.AppendIPv6(key("SrcAddrIp"), netip.MustParseAddr("2001:db8::2"))

	got := map[ColumnKey]Value{}
	for _, k := range []ColumnKey{
		ColumnTimeReceived, ColumnSamplingRate, ColumnExporterAddress,
		ColumnSrcAS, ColumnDstAS, ColumnSrcAddr, ColumnDstAddr,
		ColumnBytes, ColumnSrcPort, ColumnIPTTL, ColumnPackets,
		ColumnExporterName, ColumnExporterGroup, ColumnSrcCountry,
		ColumnInIfBoundary, ColumnOutIfBoundary, ColumnSrcAddrNAT, ColumnDstAddrNAT,
		ColumnDstASPath,
		key("SrcAddrNumber"), key("SrcAddrName"), key("SrcAddrIp"),
		ColumnKey(10000),
	} {
		got[k] = bf.Value(k)
	}
	expected := map[ColumnKey]Value{
		// Appended on Finalize()
		ColumnTimeReceived:    {Kind: ValueUint, Uint: 1000},
		ColumnSamplingRate:    {Kind: ValueUint, Uint: 100},
		ColumnExporterAddress: {Kind: ValueIP, IP: netip.MustParseAddr("::ffff:192.0.2.1")},
		ColumnSrcAS:           {Kind: ValueUint, Uint: 65000},
		ColumnDstAS:           {Kind: ValueUint},
		ColumnSrcAddr:         {Kind: ValueIP, IP: netip.MustParseAddr("2001:db8::1")},
		ColumnDstAddr:         {Kind: ValueIP, IP: netip.IPv6Unspecified()},
		// Set or not
		ColumnBytes:         {Kind: ValueUint, Uint: 1500},
		ColumnSrcPort:       {Kind: ValueUint, Uint: 443},
		ColumnIPTTL:         {Kind: ValueUint, Uint: 64},
		ColumnPackets:       {Kind: ValueUint},
		ColumnExporterName:  {Kind: ValueString, String: "router1"},
		ColumnExporterGroup: {Kind: ValueString},
		ColumnSrcCountry:    {Kind: ValueString, String: "FR"},
		ColumnInIfBoundary:  {Kind: ValueString, String: "external"},
		ColumnOutIfBoundary: {Kind: ValueString, String: "undefined"},
		ColumnSrcAddrNAT:    {Kind: ValueIP, IP: netip.MustParseAddr("::ffff:198.51.100.1")},
		ColumnDstAddrNAT:    {Kind: ValueIP, IP: netip.IPv6Unspecified()},
		// Not supported
		ColumnDstASPath:  {},
		ColumnKey(10000): {},
		// LowCardinality
		key("SrcAddrNumber"): {Kind: ValueUint, Uint: 42},
		key("SrcAddrName"):   {Kind: ValueString, String: "server"},
		key("SrcAddrIp"):     {Kind: ValueIP, IP: netip.MustParseAddr("2001:db8::2")},
	}
	if diff := helpers.Diff(got, expected); diff != "" {
		t.Fatalf("Value() (-got, +want):\n%s", diff)
	}

	// Values from the previous flow are not returned
	bf.Finalize()
	if diff := helpers.Diff(bf.Value(ColumnBytes), Value{Kind: ValueUint}); diff != "" {
		t.Fatalf("Value() after Finalize() (-got, +want):\n%s", diff)
	}
}

func TestValueKind(t *testing.T) {
	c := NewMock(t).EnableAllColumns()
	bf := c.NewFlowMessage()
	got := map[string]ValueKind{}
	expected := map[string]ValueKind{}
	for _, column := range c.Columns() {
		// Columns not provided by the outlet have no kind
		got[column.Name] = ValueNone
		if column.shouldProvideValue() {
			got[column.Name] = bf.Value(column.Key).Kind
		}
		expected[column.Name] = column.ValueKind
	}
	if diff := helpers.Diff(got, expected); diff != "" {
		t.Fatalf("Value().Kind (-got, +want):\n%s", diff)
	}
}

func TestValueReversed(t *testing.T) {
	c := NewMock(t)
	bf := c.NewFlowMessage()
	bf.Reverse()
	defer func() {
		if recover() == nil {
			t.Fatal("Value() did not panic on a reversed flow")
		}
	}()
	bf.Value(ColumnSrcAddr)
}
