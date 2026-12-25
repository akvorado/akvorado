// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"akvorado/common/helpers/bimap"
	"akvorado/common/pb"

	"github.com/bits-and-blooms/bitset"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// InterfaceBoundary identifies wether the interface is facing inside or outside the network.
type InterfaceBoundary uint

const (
	// InterfaceBoundaryUndefined means we don't know about the interface.
	InterfaceBoundaryUndefined InterfaceBoundary = iota
	// InterfaceBoundaryExternal means this interface is facing outside our network
	InterfaceBoundaryExternal
	// InterfaceBoundaryInternal means this interface is facing inside our network
	InterfaceBoundaryInternal
)

var (
	interfaceBoundaryMap = bimap.New(map[InterfaceBoundary]string{
		InterfaceBoundaryUndefined: "undefined",
		InterfaceBoundaryExternal:  "external",
		InterfaceBoundaryInternal:  "internal",
	})
	errUnknownInterfaceBoundary = errors.New("unknown interface boundary")
)

// MarshalText turns an interface boundary to text
func (ib InterfaceBoundary) MarshalText() ([]byte, error) {
	got, ok := interfaceBoundaryMap.LoadValue(ib)
	if ok {
		return []byte(got), nil
	}
	return nil, errUnknownInterfaceBoundary
}

// String turns an interface boundary to string
func (ib InterfaceBoundary) String() string {
	got, _ := interfaceBoundaryMap.LoadValue(ib)
	return got
}

// UnmarshalText provides an interface boundary from text
func (ib *InterfaceBoundary) UnmarshalText(input []byte) error {
	if len(input) == 0 {
		*ib = InterfaceBoundaryUndefined
		return nil
	}
	got, ok := interfaceBoundaryMap.LoadKey(string(input))
	if ok {
		*ib = got
		return nil
	}
	return errUnknownInterfaceBoundary
}

// PacketSizeBucketBounds are the exclusive upper bounds of the buckets
// of the PacketSizeBucket column. A last bucket gets the larger sizes.
var PacketSizeBucketBounds = [...]uint64{
	64, 128, 256, 512, 768, 1024, 1280, 1501,
	2048, 3072, 4096, 8192, 10240, 16384, 32768, 65536,
}

// Direction identifies the direction of the flow.
type Direction uint

const (
	// DirectionUndefined means we don't know about the direction
	DirectionUndefined Direction = iota
	// DirectionIngress means the packet is ingress
	DirectionIngress
	// DirectionEgress means the packet is egress
	DirectionEgress
)

var (
	directionMap = bimap.New(map[Direction]string{
		DirectionUndefined: "undefined",
		DirectionIngress:   "ingress",
		DirectionEgress:    "egress",
	})
	errUnknownDirection = errors.New("unknown direction")
)

// MarshalText turns a direction into text
func (d Direction) MarshalText() ([]byte, error) {
	got, ok := directionMap.LoadValue(d)
	if ok {
		return []byte(got), nil
	}
	return nil, errUnknownDirection
}

// String turns a direction to string
func (d Direction) String() string {
	got, _ := directionMap.LoadValue(d)
	return got
}

// UnmarshalText provides a direction from text
func (d *Direction) UnmarshalText(input []byte) error {
	if len(input) == 0 {
		*d = DirectionUndefined
		return nil
	}
	got, ok := directionMap.LoadKey(string(input))
	if ok {
		*d = got
		return nil
	}
	return errUnknownDirection
}

const (
	// DictionaryASNs is the name of the asns clickhouse dictionary.
	DictionaryASNs string = "asns"
	// DictionaryProtocols is the name of the protocols clickhouse dictionary.
	DictionaryProtocols string = "protocols"
	// DictionaryICMP is the name of the icmp clickhouse dictionary.
	DictionaryICMP string = "icmp"
	// DictionaryTCP is the name of the TCP clickhouse dictionary
	DictionaryTCP string = "tcp"
	// DictionaryUDP is the name of the UDP clickhouse dictionary
	DictionaryUDP string = "udp"
)

// revive:disable
const (
	ColumnTimeReceived ColumnKey = iota + 1
	ColumnSamplingRate
	ColumnEType
	ColumnProto
	ColumnBytes
	ColumnPackets
	ColumnPacketSize
	ColumnPacketSizeBucket
	ColumnForwardingStatus
	ColumnFlowDirection
	ColumnExporterAddress
	ColumnExporterName
	ColumnExporterGroup
	ColumnExporterRole
	ColumnExporterSite
	ColumnExporterRegion
	ColumnExporterTenant
	ColumnSrcAddr
	ColumnDstAddr
	ColumnSrcNetMask
	ColumnDstNetMask
	ColumnSrcNetPrefix
	ColumnDstNetPrefix
	ColumnSrcAS
	ColumnDstAS
	ColumnSrcVlan
	ColumnDstVlan
	ColumnSrcPort
	ColumnDstPort
	ColumnSrcNetName
	ColumnDstNetName
	ColumnSrcNetRole
	ColumnDstNetRole
	ColumnSrcNetSite
	ColumnDstNetSite
	ColumnSrcNetRegion
	ColumnDstNetRegion
	ColumnSrcNetTenant
	ColumnDstNetTenant
	ColumnSrcCountry
	ColumnDstCountry
	ColumnSrcGeoState
	ColumnDstGeoState
	ColumnSrcGeoCity
	ColumnDstGeoCity
	ColumnDstASPath
	ColumnDst1stAS
	ColumnDst2ndAS
	ColumnDst3rdAS
	ColumnSrcCommunities
	ColumnSrcLargeCommunities
	ColumnDstCommunities
	ColumnDstLargeCommunities
	ColumnInIfName
	ColumnOutIfName
	ColumnInIfDescription
	ColumnOutIfDescription
	ColumnInIfSpeed
	ColumnOutIfSpeed
	ColumnInIfProvider
	ColumnOutIfProvider
	ColumnInIfConnectivity
	ColumnOutIfConnectivity
	ColumnInIfBoundary
	ColumnOutIfBoundary
	ColumnSrcAddrNAT
	ColumnDstAddrNAT
	ColumnSrcPortNAT
	ColumnDstPortNAT
	ColumnSrcMAC
	ColumnDstMAC
	ColumnIPTTL
	ColumnIPTos
	ColumnIPFragmentID
	ColumnIPFragmentOffset
	ColumnIPv6FlowLabel
	ColumnTCPFlags
	ColumnICMPv4
	ColumnICMPv4Type
	ColumnICMPv4Code
	ColumnICMPv6
	ColumnICMPv6Type
	ColumnICMPv6Code
	ColumnNextHop
	ColumnMPLSLabels
	ColumnMPLS1stLabel
	ColumnMPLS2ndLabel
	ColumnMPLS3rdLabel
	ColumnMPLS4thLabel
	ColumnIngressVRFID
	ColumnEgressVRFID
	ColumnSrcOuterAddr
	ColumnDstOuterAddr
	ColumnIPOuterTos
	ColumnDecapProto

	// ColumnLast points to after the last static column, custom dictionaries
	// (dynamic columns) come after ColumnLast
	ColumnLast
)

const (
	ColumnGroupL2 ColumnGroup = iota + 1
	ColumnGroupNAT
	ColumnGroupL3L4
	ColumnGroupOuter

	ColumnGroupLast
)

// revive:enable

// Flows is the data schema for flows tables. Any column starting with Src/InIf
// will be duplicated as Dst/OutIf during init. That's not the case for columns
// in `PrimaryKeys'.
func flows() Schema {
	return Schema{
		clickhousePrimaryKeys: []ColumnKey{
			ColumnTimeReceived,
			ColumnExporterAddress,
			ColumnEType,
			ColumnProto,
			ColumnInIfName,
			ColumnSrcAS,
			ColumnForwardingStatus,
			ColumnOutIfName,
			ColumnDstAS,
			ColumnSamplingRate,
		},
		columns: []Column{
			{
				Key:                 ColumnTimeReceived,
				NoDisable:           true,
				ClickHouseType:      "DateTime",
				ClickHouseCodec:     "DoubleDelta, LZ4",
				ConsoleNotDimension: true,
			},
			{Key: ColumnSamplingRate, NoDisable: true, ClickHouseType: "UInt64", ConsoleNotDimension: true},
			{Key: ColumnExporterAddress, ParserType: "ip", ClickHouseType: "LowCardinality(IPv6)"},
			{Key: ColumnExporterName, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnExporterGroup, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnExporterRole, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnExporterSite, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnExporterRegion, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnExporterTenant, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{
				Key:                ColumnSrcAddr,
				ParserType:         "ip",
				ClickHouseMainOnly: true,
				ClickHouseType:     "IPv6",
				ClickHouseCodec:    "ZSTD(1)",
				ConsoleTruncateIP:  true,
			},
			{
				Key:                 ColumnSrcNetMask,
				ClickHouseMainOnly:  true,
				ClickHouseType:      "UInt8",
				ConsoleNotDimension: true,
			},
			{
				Key:                        ColumnSrcNetPrefix,
				ParserType:                 "prefix",
				ClickHouseMainOnly:         true,
				ClickHouseType:             "String",
				ClickHouseMaterializedType: "LowCardinality(String)",
				ClickHouseAlias: `CASE
 WHEN EType = 0x800 THEN concat(replaceRegexpOne(IPv6CIDRToRange(SrcAddr, (96 + SrcNetMask)::UInt8).1::String, '^::ffff:', ''), '/', SrcNetMask::String)
 WHEN EType = 0x86dd THEN concat(IPv6CIDRToRange(SrcAddr, SrcNetMask).1::String, '/', SrcNetMask::String)
 ELSE ''
END`,
			},
			{Key: ColumnSrcAS, ParserType: "asn", ClickHouseType: "UInt32"},
			{Key: ColumnSrcNetName, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnSrcNetRole, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnSrcNetSite, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnSrcNetRegion, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnSrcNetTenant, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnSrcVlan, ParserType: "uint", ClickHouseType: "UInt16", Disabled: true, Group: ColumnGroupL2},
			{Key: ColumnSrcCountry, ParserType: "string", ClickHouseType: "FixedString(2)"},
			{
				Key:        ColumnSrcGeoCity,
				ParserType: "string",
				/* Cardinality is expected to be low. Maxmind may have ~100k
				   cities, but it is unlikely we get traffic from all of
				   them. And that would still be OK. */
				ClickHouseType: "LowCardinality(String)",
			},
			{Key: ColumnSrcGeoState, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{
				Key:                ColumnDstASPath,
				ParserType:         "aspath",
				ClickHouseMainOnly: true,
				ClickHouseType:     "Array(UInt32)",
			},
			{
				Key:                    ColumnDst1stAS,
				Depends:                []ColumnKey{ColumnDstASPath},
				ParserType:             "asn",
				ClickHouseType:         "UInt32",
				ClickHouseGenerateFrom: "c_DstASPath[1]",
			},
			{
				Key:                    ColumnDst2ndAS,
				Depends:                []ColumnKey{ColumnDstASPath},
				ParserType:             "asn",
				ClickHouseType:         "UInt32",
				ClickHouseGenerateFrom: "c_DstASPath[2]",
			},
			{
				Key:                    ColumnDst3rdAS,
				Depends:                []ColumnKey{ColumnDstASPath},
				ParserType:             "asn",
				ClickHouseType:         "UInt32",
				ClickHouseGenerateFrom: "c_DstASPath[3]",
			},
			{
				Key:                ColumnSrcCommunities,
				ParserType:         "community",
				ClickHouseMainOnly: true,
				ClickHouseType:     "Array(UInt32)",
				Disabled:           true,
			},
			{
				Key:                ColumnDstCommunities,
				ParserType:         "community",
				ClickHouseMainOnly: true,
				ClickHouseType:     "Array(UInt32)",
				// Disabled: false,
			},
			{
				Key:                 ColumnSrcLargeCommunities,
				ClickHouseMainOnly:  true,
				ClickHouseType:      "Array(UInt128)",
				ConsoleNotDimension: true,
				Disabled:            true,
			},
			{
				Key:                 ColumnDstLargeCommunities,
				ClickHouseMainOnly:  true,
				ClickHouseType:      "Array(UInt128)",
				ConsoleNotDimension: true,
				// Disabled: false,
			},
			{Key: ColumnInIfName, ParserType: "string", ClickHouseType: "LowCardinality(String)"},
			{Key: ColumnInIfDescription, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnInIfSpeed, ParserType: "uint", ClickHouseType: "UInt32", ClickHouseNotSortingKey: true},
			{Key: ColumnInIfConnectivity, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{Key: ColumnInIfProvider, ParserType: "string", ClickHouseType: "LowCardinality(String)", ClickHouseNotSortingKey: true},
			{
				Key:        ColumnInIfBoundary,
				ParserType: "enum",
				ClickHouseEnum: []string{
					InterfaceBoundaryUndefined: "undefined",
					InterfaceBoundaryExternal:  "external",
					InterfaceBoundaryInternal:  "internal",
				},
				ClickHouseNotSortingKey: true,
			},
			{Key: ColumnEType, ParserType: "etype", ClickHouseType: "UInt32"}, // TODO: UInt16 but hard to change, primary key
			{Key: ColumnProto, ParserType: "proto", ClickHouseType: "UInt32"}, // TODO: UInt8 but hard to change, primary key
			{Key: ColumnSrcPort, ParserType: "uint", ClickHouseType: "UInt16", ClickHouseMainOnly: true},
			{
				Key:                     ColumnBytes,
				NoDisable:               true,
				ClickHouseType:          "UInt64",
				ClickHouseCodec:         "T64, LZ4",
				ClickHouseNotSortingKey: true,
				ConsoleNotDimension:     true,
			},
			{
				Key:                     ColumnPackets,
				NoDisable:               true,
				ClickHouseType:          "UInt64",
				ClickHouseCodec:         "T64, LZ4",
				ClickHouseNotSortingKey: true,
				ConsoleNotDimension:     true,
			},
			{
				Key:             ColumnPacketSize,
				Depends:         []ColumnKey{ColumnBytes, ColumnPackets},
				ParserType:      "uint",
				ClickHouseType:  "UInt64",
				ClickHouseAlias: "intDiv(Bytes, Packets)",
			},
			{
				Key:            ColumnPacketSizeBucket,
				Depends:        []ColumnKey{ColumnPacketSize},
				ClickHouseType: "LowCardinality(String)",
				ClickHouseAlias: func() string {
					conditions := []string{}
					last := uint64(0)
					for _, boundary := range PacketSizeBucketBounds {
						conditions = append(conditions, fmt.Sprintf("PacketSize < %d, '%d-%d'",
							boundary, last, boundary-1))
						last = boundary
					}
					conditions = append(conditions, fmt.Sprintf("'%d-Inf'", last))
					return fmt.Sprintf("multiIf(%s)", strings.Join(conditions, ", "))
				}(),
			},
			{Key: ColumnForwardingStatus, ParserType: "uint", ClickHouseType: "UInt32"}, // TODO: UInt8 but hard to change, primary key
			{
				Key:        ColumnFlowDirection,
				ParserType: "enum",
				ClickHouseEnum: []string{
					DirectionUndefined: "undefined",
					DirectionIngress:   "ingress",
					DirectionEgress:    "egress",
				},
			},
			{
				Key:                ColumnSrcAddrNAT,
				Disabled:           true,
				Group:              ColumnGroupNAT,
				ParserType:         "ip",
				ClickHouseType:     "IPv6",
				ClickHouseMainOnly: true,
				ConsoleTruncateIP:  true,
			},
			{
				Key:                ColumnSrcPortNAT,
				Disabled:           true,
				Group:              ColumnGroupNAT,
				ParserType:         "uint",
				ClickHouseType:     "UInt16",
				ClickHouseMainOnly: true,
			},
			{Key: ColumnSrcMAC, Disabled: true, Group: ColumnGroupL2, ParserType: "mac", ClickHouseType: "UInt64"},
			{Key: ColumnIPTTL, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{Key: ColumnIPTos, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{Key: ColumnIPFragmentID, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt32"},
			{Key: ColumnIPFragmentOffset, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt16"},
			{Key: ColumnIPv6FlowLabel, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt32"},
			{Key: ColumnTCPFlags, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt16"},
			{Key: ColumnICMPv4Type, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{Key: ColumnICMPv4Code, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{Key: ColumnICMPv6Type, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{Key: ColumnICMPv6Code, Disabled: true, Group: ColumnGroupL3L4, ParserType: "uint", ClickHouseType: "UInt8"},
			{
				Key:            ColumnICMPv4,
				Depends:        []ColumnKey{ColumnProto, ColumnICMPv4Type, ColumnICMPv4Code},
				Disabled:       true,
				Group:          ColumnGroupL3L4,
				ParserType:     "string",
				ClickHouseType: "LowCardinality(String)",
				ClickHouseAlias: `if(Proto = 1, ` +
					fmt.Sprintf(`dictGetOrDefault('%s', 'name', tuple(Proto, ICMPv4Type, ICMPv4Code), `, DictionaryICMP) +
					`concat(toString(ICMPv4Type), '/', toString(ICMPv4Code))), '')`,
			},
			{
				Key:            ColumnICMPv6,
				Depends:        []ColumnKey{ColumnProto, ColumnICMPv6Type, ColumnICMPv6Code},
				Disabled:       true,
				Group:          ColumnGroupL3L4,
				ParserType:     "string",
				ClickHouseType: "LowCardinality(String)",
				ClickHouseAlias: `if(Proto = 58, ` +
					fmt.Sprintf(`dictGetOrDefault('%s', 'name', tuple(Proto, ICMPv6Type, ICMPv6Code), `, DictionaryICMP) +
					`concat(toString(ICMPv6Type), '/', toString(ICMPv6Code))), '')`,
			},
			{
				Key:             ColumnNextHop,
				Disabled:        true,
				ParserType:      "ip",
				ClickHouseType:  "LowCardinality(IPv6)",
				ClickHouseCodec: "ZSTD(1)",
			},
			{
				Key:                ColumnMPLSLabels,
				Disabled:           true,
				ClickHouseMainOnly: true,
				ClickHouseType:     "Array(UInt32)",
				ParserType:         "array(uint)",
			},
			{
				Key:                ColumnMPLS1stLabel,
				Disabled:           true,
				Depends:            []ColumnKey{ColumnMPLSLabels},
				ClickHouseMainOnly: true,
				ClickHouseType:     "UInt32",
				ClickHouseAlias:    "MPLSLabels[1]",
				ParserType:         "uint",
			},
			{
				Key:                ColumnMPLS2ndLabel,
				Disabled:           true,
				Depends:            []ColumnKey{ColumnMPLSLabels},
				ClickHouseMainOnly: true,
				ClickHouseType:     "UInt32",
				ClickHouseAlias:    "MPLSLabels[2]",
				ParserType:         "uint",
			},
			{
				Key:                ColumnMPLS3rdLabel,
				Disabled:           true,
				Depends:            []ColumnKey{ColumnMPLSLabels},
				ClickHouseMainOnly: true,
				ClickHouseType:     "UInt32",
				ClickHouseAlias:    "MPLSLabels[3]",
				ParserType:         "uint",
			},
			{
				Key:                ColumnMPLS4thLabel,
				Disabled:           true,
				Depends:            []ColumnKey{ColumnMPLSLabels},
				ClickHouseMainOnly: true,
				ClickHouseType:     "UInt32",
				ClickHouseAlias:    "MPLSLabels[4]",
				ParserType:         "uint",
			},
			{Key: ColumnIngressVRFID, Disabled: true, ParserType: "uint", ClickHouseType: "UInt32"},
			{Key: ColumnEgressVRFID, Disabled: true, ParserType: "uint", ClickHouseType: "UInt32"},
			{
				Key:                ColumnSrcOuterAddr,
				Disabled:           true,
				Group:              ColumnGroupOuter,
				ParserType:         "ip",
				ClickHouseMainOnly: true,
				ClickHouseType:     "IPv6",
				ClickHouseCodec:    "ZSTD(1)",
			},
			{
				Key:                ColumnDstOuterAddr,
				Disabled:           true,
				Group:              ColumnGroupOuter,
				ParserType:         "ip",
				ClickHouseMainOnly: true,
				ClickHouseType:     "IPv6",
				ClickHouseCodec:    "ZSTD(1)",
			},
			{Key: ColumnIPOuterTos, Disabled: true, Group: ColumnGroupOuter, ParserType: "uint", ClickHouseType: "UInt8"},
			{
				Key:            ColumnDecapProto,
				Disabled:       true,
				Group:          ColumnGroupOuter,
				ParserType:     "string",
				ClickHouseType: fmt.Sprintf("Enum8('none' = %d, 'ipip' = %d, 'gre' = %d, 'vxlan' = %d, 'srv6' = %d)", pb.RawFlow_DECAP_NONE, pb.RawFlow_DECAP_IPIP, pb.RawFlow_DECAP_GRE, pb.RawFlow_DECAP_VXLAN, pb.RawFlow_DECAP_SRV6),
			},
		},
	}.finalize()
}

// shouldProvideValue tells if we should send a value for this column to ClickHouse.
func (column *Column) shouldProvideValue() bool {
	return column.ClickHouseGenerateFrom == "" && column.ClickHouseAlias == ""
}

func (schema Schema) finalize() Schema {
	ncolumns := []Column{}
	for _, column := range schema.columns {
		// Add true name
		name, ok := columnNameMap.LoadValue(column.Key)
		if !ok {
			panic(fmt.Sprintf("missing name mapping for %d", column.Key))
		}
		if column.Name == "" {
			column.Name = name
		}

		if column.ClickHouseEnum != nil {
			values := make([]string, len(column.ClickHouseEnum))
			for i, name := range column.ClickHouseEnum {
				values[i] = fmt.Sprintf("'%s' = %d", name, i)
			}
			column.ClickHouseType = fmt.Sprintf("Enum8(%s)", strings.Join(values, ", "))
		}

		// Non-main columns with an alias are NotSortingKey
		if !column.ClickHouseMainOnly && column.ClickHouseAlias != "" {
			column.ClickHouseNotSortingKey = true
		}

		// Deduplicate dependencies
		slices.Sort(column.Depends)
		column.Depends = slices.Compact(column.Depends)

		ncolumns = append(ncolumns, column)

		// Expand the schema Src → Dst and InIf → OutIf
		alreadyExists := func(name string) bool {
			key, _ := columnNameMap.LoadKey(name)
			for _, column := range schema.columns {
				if column.Key == key {
					return true
				}
			}
			return false
		}
		swapPrefix := func(source, target string) {
			if strings.HasPrefix(column.Name, source) {
				column.Name = fmt.Sprintf("%s%s", target, column.Name[len(source):])
				if !alreadyExists(column.Name) {
					key, ok := columnNameMap.LoadKey(column.Name)
					if !ok && column.Key >= ColumnLast {
						// Custom columns only exist for the configured dimensions
						return
					}
					if !ok {
						panic(fmt.Sprintf("missing name mapping for %q", column.Name))
					}
					column.Key = key
					column.ClickHouseAlias = strings.ReplaceAll(column.ClickHouseAlias, source, target)
					column.ClickHouseGenerateFrom = strings.ReplaceAll(column.ClickHouseGenerateFrom, source, target)
					ncolumns = append(ncolumns, column)
				}
			}
		}
		swapPrefix("Src", "Dst")
		swapPrefix("InIf", "OutIf")
	}
	schema.columns = ncolumns

	// Derive the kind of the values and the Protobuf field from the ClickHouse
	// type, for the columns provided by the outlet. Protobuf field numbers are
	// sequential.
	protobufIndex := 1
	for i := range schema.columns {
		column := &schema.columns[i]
		if !column.shouldProvideValue() {
			column.ValueKind = ValueNone
			column.ProtobufIndex = -1
			continue
		}
		t := column.ClickHouseType
		switch {
		case t == "String", t == "LowCardinality(String)", strings.HasPrefix(t, "FixedString("):
			column.ValueKind = ValueString
			column.ProtobufType = protoreflect.StringKind
		case strings.HasPrefix(t, "Enum8("):
			// Read by name, encoded by value
			column.ValueKind = ValueString
			column.ProtobufType = protoreflect.Uint32Kind
		case t == "UInt64", t == "LowCardinality(UInt64)":
			column.ValueKind = ValueUint
			column.ProtobufType = protoreflect.Uint64Kind
		case t == "UInt32", t == "UInt16", t == "UInt8", t == "DateTime",
			t == "LowCardinality(UInt32)", t == "LowCardinality(UInt16)", t == "LowCardinality(UInt8)":
			column.ValueKind = ValueUint
			column.ProtobufType = protoreflect.Uint32Kind
		case t == "IPv6", t == "LowCardinality(IPv6)":
			column.ValueKind = ValueIP
			column.ProtobufType = protoreflect.BytesKind
		case t == "Array(UInt32)":
			column.ProtobufType = protoreflect.Uint32Kind
			column.ProtobufRepeated = true
		case t == "Array(UInt128)":
			column.ProtobufType = protoreflect.BytesKind
			column.ProtobufRepeated = true
		default:
			column.ProtobufIndex = -1
			continue
		}
		if column.ProtobufIndex == 0 {
			column.ProtobufIndex = protowire.Number(protobufIndex)
			protobufIndex++
		}
	}

	// Build column index
	maxKey := ColumnTimeReceived
	for _, column := range schema.columns {
		if column.Key > maxKey {
			maxKey = column.Key
		}
	}
	schema.columnIndex = make([]*Column, maxKey+1)
	for i, column := range schema.columns {
		schema.columnIndex[column.Key] = &schema.columns[i]
	}

	// Update disabledGroups
	schema.disabledGroups = *bitset.New(uint(ColumnGroupLast))
	for group := range ColumnGroupLast {
		schema.disabledGroups.Set(uint(group))
		for _, column := range schema.columns {
			if !column.Disabled && column.Group == group {
				schema.disabledGroups.Clear(uint(group))
			}
		}
	}

	return schema
}
