// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema

import (
	"bytes"
	"net/netip"

	"github.com/ClickHouse/ch-go/proto"
)

// ValueKind is the kind of a value.
type ValueKind int

const (
	// ValueNone is for a column whose value cannot be read.
	ValueNone ValueKind = iota
	// ValueUint is for an unsigned integer.
	ValueUint
	// ValueString is for a string. An enum is a string with the name of the
	// value.
	ValueString
	// ValueIP is for an IP address.
	ValueIP
)

// Value is the value of a column for the current flow.
type Value struct {
	Kind   ValueKind
	Uint   uint64
	String string
	IP     netip.Addr
}

// Value returns the value of the provided column for the current flow. It
// should be called before Finalize(). A column which was not set returns its
// zero value. The direction of the flow should not be reversed.
func (bf *FlowMessage) Value(columnKey ColumnKey) Value {
	if bf.reversed {
		panic("cannot read a value from a reversed flow")
	}
	if !bf.batch.columnSet.Test(uint(columnKey)) {
		// Some columns are only appended on Finalize()
		switch columnKey {
		case ColumnTimeReceived:
			return Value{Kind: ValueUint, Uint: uint64(bf.TimeReceived)}
		case ColumnSamplingRate:
			return Value{Kind: ValueUint, Uint: bf.SamplingRate}
		case ColumnExporterAddress:
			return ipValue(bf.ExporterAddress)
		case ColumnSrcAS:
			return Value{Kind: ValueUint, Uint: uint64(bf.SrcAS)}
		case ColumnDstAS:
			return Value{Kind: ValueUint, Uint: uint64(bf.DstAS)}
		case ColumnSrcNetMask:
			return Value{Kind: ValueUint, Uint: uint64(bf.SrcNetMask)}
		case ColumnDstNetMask:
			return Value{Kind: ValueUint, Uint: uint64(bf.DstNetMask)}
		case ColumnSrcAddr:
			return ipValue(bf.SrcAddr)
		case ColumnDstAddr:
			return ipValue(bf.DstAddr)
		case ColumnNextHop:
			return ipValue(bf.NextHop)
		case ColumnSrcVlan:
			return Value{Kind: ValueUint, Uint: uint64(bf.SrcVlan)}
		case ColumnDstVlan:
			return Value{Kind: ValueUint, Uint: uint64(bf.DstVlan)}
		}
	}
	if int(columnKey) >= len(bf.batch.columns) {
		return Value{}
	}
	set := bf.batch.columnSet.Test(uint(columnKey))
	switch col := bf.batch.columns[columnKey].(type) {
	case *proto.ColUInt64:
		return uintValue(*col, set)
	case *proto.ColUInt32:
		return uintValue(*col, set)
	case *proto.ColUInt16:
		return uintValue(*col, set)
	case *proto.ColUInt8:
		return uintValue(*col, set)
	case *proto.ColLowCardinality[uint64]:
		return uintValue(col.Values, set)
	case *proto.ColLowCardinality[uint32]:
		return uintValue(col.Values, set)
	case *proto.ColLowCardinality[uint16]:
		return uintValue(col.Values, set)
	case *proto.ColLowCardinality[uint8]:
		return uintValue(col.Values, set)
	case *proto.ColDateTime:
		v := Value{Kind: ValueUint}
		if set {
			v.Uint = uint64(col.Data[len(col.Data)-1])
		}
		return v
	case *proto.ColEnum8:
		var index int
		if set {
			index = int((*col)[len(*col)-1])
		}
		v := Value{Kind: ValueString}
		if names := bf.schema.columnIndex[columnKey].ClickHouseEnum; index < len(names) {
			v.String = names[index]
		}
		return v
	case *proto.ColLowCardinality[string]:
		v := Value{Kind: ValueString}
		if set {
			v.String = col.Values[len(col.Values)-1]
		}
		return v
	case *proto.ColFixedStr:
		v := Value{Kind: ValueString}
		if set {
			v.String = string(bytes.TrimRight(col.Buf[len(col.Buf)-col.Size:], "\x00"))
		}
		return v
	case *proto.ColIPv6:
		if set {
			return ipValue(netip.AddrFrom16((*col)[len(*col)-1]))
		}
		return ipValue(netip.Addr{})
	case *proto.ColLowCardinality[proto.IPv6]:
		if set {
			return ipValue(netip.AddrFrom16(col.Values[len(col.Values)-1]))
		}
		return ipValue(netip.Addr{})
	}
	return Value{}
}

func uintValue[T uint8 | uint16 | uint32 | uint64](col []T, set bool) Value {
	v := Value{Kind: ValueUint}
	if set {
		v.Uint = uint64(col[len(col)-1])
	}
	return v
}

// ipValue returns the value for an IP address. Like ClickHouse, a missing IP
// address is "::".
func ipValue(ip netip.Addr) Value {
	if !ip.IsValid() {
		ip = netip.IPv6Unspecified()
	}
	return Value{Kind: ValueIP, IP: ip}
}
