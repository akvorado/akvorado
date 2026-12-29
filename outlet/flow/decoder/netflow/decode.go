// SPDX-FileCopyrightText: 2023 Free Mobile
// SPDX-FileCopyrightText: 2021 NetSampler
// SPDX-License-Identifier: AGPL-3.0-only AND BSD-3-Clause

package netflow

import (
	"bytes"
	"encoding/binary"
	"net/netip"

	"akvorado/common/constants"
	"akvorado/common/helpers"
	"akvorado/common/pb"
	"akvorado/common/schema"
	"akvorado/outlet/flow/decoder"

	"github.com/bits-and-blooms/bitset"
	"github.com/netsampler/goflow2/v3/decoders/netflow"
	"github.com/netsampler/goflow2/v3/decoders/netflowlegacy"
)

// When decoding, we use IPFIX information element identifiers. However, it
// should be noted, as per RFC 5102, IPFIX "Information Element identifier
// values in the sub-range of 1-127 are compatible with field types used by
// NetFlow version 9 [RFC3954]."

// Used for RFC 5103
type direction uint

const (
	reversePEN                 = 29305
	directionForward direction = iota
	directionReverse
)

// https://www.iana.org/assignments/psamp-parameters
const (
	psampReserved             = 0
	psampSystematicCountBased = 1
	psampSystematicTimeBased  = 2
	psampRandomNOutOfN        = 3 // https://www.rfc-editor.org/info/rfc5476#section-6.5.2.3
	psampUniformProbabilistic = 4
)

const juniperPEN = 2636

func (nd *Decoder) decodeNFv5(packet *netflowlegacy.PacketNetFlowV5, ts, sysUptime uint64, options decoder.Options, bf *schema.FlowMessage, finalize decoder.FinalizeFlowFunc) {
	for _, record := range packet.Records {
		// The two upper bits are the sampling mode. 0: no sampling. 1: 1 packet
		// out of every N. 2: random.
		bf.SamplingRate = uint64(packet.SamplingInterval & 0x3fff)
		bf.InIf = uint32(record.Input)
		bf.OutIf = uint32(record.Output)
		bf.SrcAddr = decodeIPFromUint32(uint32(record.SrcAddr))
		bf.DstAddr = decodeIPFromUint32(uint32(record.DstAddr))
		bf.NextHop = decodeIPFromUint32(uint32(record.NextHop))
		bf.SrcNetMask = record.SrcMask
		bf.DstNetMask = record.DstMask
		bf.SrcAS = uint32(record.SrcAS)
		bf.DstAS = uint32(record.DstAS)
		bf.AppendUint(schema.ColumnBytes, uint64(record.DOctets))
		bf.AppendUint(schema.ColumnPackets, uint64(record.DPkts))
		bf.AppendUint(schema.ColumnEType, constants.ETypeIPv4)
		bf.AppendUint(schema.ColumnProto, uint64(record.Proto))
		bf.AppendUint(schema.ColumnSrcPort, uint64(record.SrcPort))
		bf.AppendUint(schema.ColumnDstPort, uint64(record.DstPort))
		if !nd.d.Schema.IsDisabled(schema.ColumnGroupL3L4) {
			bf.AppendUint(schema.ColumnIPTos, uint64(record.Tos))
			bf.AppendUint(schema.ColumnTCPFlags, uint64(record.TCPFlags))
		}
		if options.TimestampSource == pb.RawFlow_TS_NETFLOW_FIRST_SWITCHED {
			bf.TimeReceived = uptimeToUnix(ts, sysUptime, uint64(record.First))
		}
		if bf.SamplingRate == 0 {
			bf.SamplingRate = 1
		}
		finalize()
	}
}

func (nd *Decoder) decodeNFv9IPFIX(version uint16, obsDomainID uint32, flowSets []any, tao *templatesAndOptions, ts, sysUptime uint64, options decoder.Options, exporter string, bf *schema.FlowMessage, finalize decoder.FinalizeFlowFunc) {
	// Look for sampling rate in option data flowsets
	for _, flowSet := range flowSets {
		switch tFlowSet := flowSet.(type) {
		case netflow.OptionsDataFlowSet:
			for _, record := range tFlowSet.Records {
				var (
					samplingRate                uint32
					samplerID                   uint64
					packetInterval, packetSpace uint32
					selectorAlgorithm           uint16
					samplingSize                uint32
					samplingPopulation          uint32
				)
				if version == 10 {
					// IOS XE uses the sampler ID as a scope. Ignore selectorId: IOS XR
					// uses it as a scope, but its flows have no selector ID.
					for _, field := range record.ScopesValues {
						v, ok := field.Value.([]byte)
						if ok && !field.PenProvided && field.Type == netflow.IPFIX_FIELD_samplerId {
							samplerID = decodeUNumber(v)
						}
					}
				}
				for _, field := range record.OptionsValues {
					v, ok := field.Value.([]byte)
					if !ok || field.PenProvided {
						continue
					}
					switch field.Type {
					case netflow.IPFIX_FIELD_samplingInterval, netflow.IPFIX_FIELD_samplerRandomInterval:
						samplingRate = uint32(decodeUNumber(v))
					case netflow.IPFIX_FIELD_samplerId, netflow.IPFIX_FIELD_selectorId:
						samplerID = uint64(decodeUNumber(v))
					case netflow.IPFIX_FIELD_samplingPacketInterval:
						packetInterval = uint32(decodeUNumber(v))
					case netflow.IPFIX_FIELD_samplingPacketSpace:
						packetSpace = uint32(decodeUNumber(v))
					case netflow.IPFIX_FIELD_selectorAlgorithm:
						selectorAlgorithm = uint16(decodeUNumber(v))
					case netflow.IPFIX_FIELD_samplingSize:
						samplingSize = uint32(decodeUNumber(v))
					case netflow.IPFIX_FIELD_samplingPopulation:
						samplingPopulation = uint32(decodeUNumber(v))
					}
				}
				switch selectorAlgorithm {
				// In case the algorithm is not defined and packetInterval is present
				case psampReserved, psampSystematicCountBased:
					if packetInterval != 0 {
						samplingRate = (packetInterval + packetSpace) / packetInterval
					}
				case psampRandomNOutOfN:
					if samplingSize != 0 {
						samplingRate = samplingPopulation / samplingSize
					}
				default:
					nd.metrics.errors.WithLabelValues(exporter, "unsupported sampling algorithm").Inc()
				}
				if samplingRate > 0 {
					tao.SetSamplingRate(version, obsDomainID, samplerID, samplingRate)
				}
			}
		case netflow.DataFlowSet:
			for _, record := range tFlowSet.Records {
				nd.decodeRecord(version, obsDomainID, tao, record.Values, ts, sysUptime, options, exporter, bf, finalize)
			}
		}
	}
}

func (nd *Decoder) decodeRecord(version uint16, obsDomainID uint32, tao *templatesAndOptions, fields []netflow.DataField, ts, sysUptime uint64, options decoder.Options, exporter string, bf *schema.FlowMessage, finalize decoder.FinalizeFlowFunc) {
	// reversePresent is a bitset for fields in the reversed direction. The
	// bitset is nil initially and fields will be added to it when we see them
	// during the first pass.
	var reversePresent *bitset.BitSet
	// needDecap is true when we need to decapsulate a packet. This requires a
	// data link frame section.
	needDecap := options.DecapsulationProtocol != pb.RawFlow_DECAP_NONE

	for _, dir := range []direction{directionForward, directionReverse} {
		var etype, dstPort, srcPort uint16
		var proto, icmpType, icmpCode uint8
		var foundIcmpTypeCode bool
		var decapOK bool
		// firstSwitched (flowStartSysUpTime in IPFIX) is converted after the
		// loop, as IPFIX needs systemInitTimeMilliseconds, which may come later.
		var firstSwitched, systemInit uint64
		var hasFirstSwitched bool
		mplsLabels := make([]uint32, 0, 5)
		for _, field := range fields {
			v, ok := field.Value.([]byte)
			if !ok {
				continue
			}

			if field.PenProvided {
				if field.Pen == reversePEN {
					// RFC 5103 handling.
					if dir == directionForward {
						// Reverse PEN and current direction is forward. Record we saw it and skip it.
						if reversePresent == nil {
							reversePresent = bitset.New(uint(field.Type))
						}
						reversePresent.Set(uint(field.Type))
						continue
					}
				} else if field.Pen == juniperPEN {
					// Juniper PEN
					switch field.Type {
					case netflow.IPFIX_FIELD_commonPropertiesId:
						// See https://www.juniper.net/documentation/us/en/software/junos/flow-monitoring/topics/topic-map/resiliency-exception-reporting.html
						if len(v) == 2 && v[0]&0xfc>>2 == 0x02 {
							// We are only interested by forwardingExceptionCode. If
							// not zero, this means the packet has been dropped. The
							// reason is platform-dependent and we don't know the
							// platform.
							switch decodeUNumber(v) & 0x03ff {
							case 0:
								bf.AppendUint(schema.ColumnForwardingStatus, 64)
							default:
								bf.AppendUint(schema.ColumnForwardingStatus, 128)
							}
						}
					}
					continue
				} else {
					// Other PENs are unhandled
					continue
				}
			} else if dir == directionReverse && reversePresent.Test(uint(field.Type)) {
				// No PEN but we saw this one and so we should use the reversed value.
				continue
			}

			switch field.Type {
			// Statistics
			case netflow.IPFIX_FIELD_octetDeltaCount, netflow.IPFIX_FIELD_postOctetDeltaCount, netflow.IPFIX_FIELD_initiatorOctets, netflow.IPFIX_FIELD_responderOctets:
				bf.AppendUint(schema.ColumnBytes, decodeUNumber(v))
			case netflow.IPFIX_FIELD_packetDeltaCount, netflow.IPFIX_FIELD_postPacketDeltaCount:
				n := decodeUNumber(v)
				if dir == directionReverse && n == 0 {
					// We are in the reverse direction, but the flow is empty.
					bf.Undo()
					return
				}
				bf.AppendUint(schema.ColumnPackets, n)
			case netflow.IPFIX_FIELD_samplingInterval, netflow.IPFIX_FIELD_samplerRandomInterval:
				bf.SamplingRate = decodeUNumber(v)
			case netflow.IPFIX_FIELD_samplerId, netflow.IPFIX_FIELD_selectorId:
				bf.SamplingRate = uint64(tao.GetSamplingRate(version, obsDomainID, decodeUNumber(v)))

			// L3
			case netflow.IPFIX_FIELD_sourceIPv4Address:
				if !isAllZeroIP(v) {
					etype = constants.ETypeIPv4
					bf.SrcAddr = decoder.DecodeIP(v)
				}
			case netflow.IPFIX_FIELD_destinationIPv4Address:
				if !isAllZeroIP(v) {
					etype = constants.ETypeIPv4
					bf.DstAddr = decoder.DecodeIP(v)
				}
			case netflow.IPFIX_FIELD_sourceIPv6Address:
				if !isAllZeroIP(v) {
					etype = constants.ETypeIPv6
					bf.SrcAddr = decoder.DecodeIP(v)
				}
			case netflow.IPFIX_FIELD_destinationIPv6Address:
				if !isAllZeroIP(v) {
					etype = constants.ETypeIPv6
					bf.DstAddr = decoder.DecodeIP(v)
				}
			case netflow.IPFIX_FIELD_sourceIPv4PrefixLength, netflow.IPFIX_FIELD_sourceIPv6PrefixLength:
				bf.SrcNetMask = uint8(decodeUNumber(v))
			case netflow.IPFIX_FIELD_destinationIPv4PrefixLength, netflow.IPFIX_FIELD_destinationIPv6PrefixLength:
				bf.DstNetMask = uint8(decodeUNumber(v))
			case netflow.IPFIX_FIELD_ipNextHopIPv4Address, netflow.IPFIX_FIELD_bgpNextHopIPv4Address, netflow.IPFIX_FIELD_ipNextHopIPv6Address, netflow.IPFIX_FIELD_bgpNextHopIPv6Address:
				if !isAllZeroIP(v) {
					bf.NextHop = decoder.DecodeIP(v)
				}

			// L4
			case netflow.IPFIX_FIELD_sourceTransportPort:
				srcPort = uint16(decodeUNumber(v))
				bf.AppendUint(schema.ColumnSrcPort, uint64(srcPort))
			case netflow.IPFIX_FIELD_destinationTransportPort:
				dstPort = uint16(decodeUNumber(v))
				bf.AppendUint(schema.ColumnDstPort, uint64(dstPort))
			case netflow.IPFIX_FIELD_protocolIdentifier:
				proto = uint8(decodeUNumber(v))
				bf.AppendUint(schema.ColumnProto, uint64(proto))

			// Network
			case netflow.IPFIX_FIELD_bgpSourceAsNumber:
				bf.SrcAS = uint32(decodeUNumber(v))
			case netflow.IPFIX_FIELD_bgpDestinationAsNumber:
				bf.DstAS = uint32(decodeUNumber(v))

			// Interfaces
			case netflow.IPFIX_FIELD_ingressInterface:
				bf.InIf = uint32(decodeUNumber(v))
			case netflow.IPFIX_FIELD_egressInterface:
				bf.OutIf = uint32(decodeUNumber(v))
			case netflow.IPFIX_FIELD_ingressPhysicalInterface:
				if bf.InIf == 0 {
					bf.InIf = uint32(decodeUNumber(v))
				}
			case netflow.IPFIX_FIELD_egressPhysicalInterface:
				if bf.OutIf == 0 {
					bf.OutIf = uint32(decodeUNumber(v))
				}

			// RFC7133 (aka IPFIX 315)
			case netflow.IPFIX_FIELD_dataLinkFrameSection:
				if l3Length := decoder.ParseEthernet(nd.d.Schema, bf, options.DecapsulationProtocol, v); l3Length > 0 {
					bf.AppendUint(schema.ColumnBytes, l3Length)
					bf.AppendUint(schema.ColumnPackets, 1)
					decapOK = true
				}

			// MPLS
			case netflow.IPFIX_FIELD_mplsTopLabelStackSection, netflow.IPFIX_FIELD_mplsLabelStackSection2, netflow.IPFIX_FIELD_mplsLabelStackSection3, netflow.IPFIX_FIELD_mplsLabelStackSection4, netflow.IPFIX_FIELD_mplsLabelStackSection5, netflow.IPFIX_FIELD_mplsLabelStackSection6, netflow.IPFIX_FIELD_mplsLabelStackSection7, netflow.IPFIX_FIELD_mplsLabelStackSection8, netflow.IPFIX_FIELD_mplsLabelStackSection9, netflow.IPFIX_FIELD_mplsLabelStackSection10:
				uv := decodeUNumber(v) >> 4
				if uv > 0 {
					mplsLabels = append(mplsLabels, uint32(uv))
				}

			// VRF
			case netflow.IPFIX_FIELD_ingressVRFID:
				bf.AppendUint(schema.ColumnIngressVRFID, decodeUNumber(v))
			case netflow.IPFIX_FIELD_egressVRFID:
				bf.AppendUint(schema.ColumnEgressVRFID, decodeUNumber(v))

			// Remaining
			case netflow.IPFIX_FIELD_forwardingStatus:
				bf.AppendUint(schema.ColumnForwardingStatus, decodeUNumber(v))
			case netflow.IPFIX_FIELD_flowDirection:
				switch decodeUNumber(v) {
				case 0:
					bf.AppendUint(schema.ColumnFlowDirection, uint64(schema.DirectionIngress))
				case 1:
					bf.AppendUint(schema.ColumnFlowDirection, uint64(schema.DirectionEgress))
				}
			default:
				if options.TimestampSource == pb.RawFlow_TS_NETFLOW_FIRST_SWITCHED {
					switch field.Type {
					case netflow.NFV9_FIELD_FIRST_SWITCHED:
						firstSwitched, hasFirstSwitched = decodeUNumber(v), true
					case netflow.IPFIX_FIELD_systemInitTimeMilliseconds:
						systemInit = decodeUNumber(v)
					case netflow.IPFIX_FIELD_flowStartSeconds:
						bf.TimeReceived = uint32(decodeUNumber(v))
					case netflow.IPFIX_FIELD_flowStartMilliseconds:
						bf.TimeReceived = uint32(decodeUNumber(v) / 1000)
					case netflow.IPFIX_FIELD_flowStartMicroseconds, netflow.IPFIX_FIELD_flowStartNanoseconds:
						bf.TimeReceived = ntpToUnix(decodeUNumber(v))
					}
				}

				if !nd.d.Schema.IsDisabled(schema.ColumnGroupNAT) {
					// NAT
					switch field.Type {
					case netflow.IPFIX_FIELD_postNATSourceIPv4Address:
						bf.AppendIPv6(schema.ColumnSrcAddrNAT, decoder.DecodeIP(v))
					case netflow.IPFIX_FIELD_postNATDestinationIPv4Address:
						bf.AppendIPv6(schema.ColumnDstAddrNAT, decoder.DecodeIP(v))
					case netflow.IPFIX_FIELD_postNAPTSourceTransportPort:
						bf.AppendUint(schema.ColumnSrcPortNAT, decodeUNumber(v))
					case netflow.IPFIX_FIELD_postNAPTDestinationTransportPort:
						bf.AppendUint(schema.ColumnDstPortNAT, decodeUNumber(v))
					}
				}

				if !nd.d.Schema.IsDisabled(schema.ColumnGroupL2) {
					// L2
					switch field.Type {
					case netflow.IPFIX_FIELD_vlanId, netflow.IPFIX_FIELD_dot1qVlanId:
						if bf.SrcVlan == 0 {
							bf.SrcVlan = uint16(decodeUNumber(v))
						}
					case netflow.IPFIX_FIELD_postVlanId, netflow.IPFIX_FIELD_postDot1qVlanId:
						if bf.DstVlan == 0 {
							bf.DstVlan = uint16(decodeUNumber(v))
						}
					case netflow.IPFIX_FIELD_sourceMacAddress, netflow.IPFIX_FIELD_postSourceMacAddress:
						bf.AppendUint(schema.ColumnSrcMAC, decodeUNumber(v))
					case netflow.IPFIX_FIELD_destinationMacAddress, netflow.IPFIX_FIELD_postDestinationMacAddress:
						bf.AppendUint(schema.ColumnDstMAC, decodeUNumber(v))
					}
				}

				if !nd.d.Schema.IsDisabled(schema.ColumnGroupL3L4) {
					// Misc L3/L4 fields
					switch field.Type {
					case netflow.IPFIX_FIELD_ipTTL, netflow.IPFIX_FIELD_minimumTTL:
						bf.AppendUint(schema.ColumnIPTTL, decodeUNumber(v))
					case netflow.IPFIX_FIELD_ipClassOfService:
						bf.AppendUint(schema.ColumnIPTos, decodeUNumber(v))
					case netflow.IPFIX_FIELD_flowLabelIPv6:
						bf.AppendUint(schema.ColumnIPv6FlowLabel, decodeUNumber(v))
					case netflow.IPFIX_FIELD_tcpControlBits:
						// The 4 most significant bits encode the TCP data
						// offset and must be ignored (RFC 9565).
						bf.AppendUint(schema.ColumnTCPFlags, decodeUNumber(v)&0x0fff)
					case netflow.IPFIX_FIELD_fragmentIdentification:
						bf.AppendUint(schema.ColumnIPFragmentID, decodeUNumber(v))
					case netflow.IPFIX_FIELD_fragmentOffset:
						bf.AppendUint(schema.ColumnIPFragmentOffset, decodeUNumber(v))

					// ICMP
					case netflow.IPFIX_FIELD_icmpTypeCodeIPv4, netflow.IPFIX_FIELD_icmpTypeCodeIPv6:
						icmpTypeCode := decodeUNumber(v)
						icmpType = uint8(icmpTypeCode >> 8)
						icmpCode = uint8(icmpTypeCode & 0xff)
						foundIcmpTypeCode = true
					case netflow.IPFIX_FIELD_icmpTypeIPv4, netflow.IPFIX_FIELD_icmpTypeIPv6:
						icmpType = uint8(decodeUNumber(v))
						foundIcmpTypeCode = true
					case netflow.IPFIX_FIELD_icmpCodeIPv4, netflow.IPFIX_FIELD_icmpCodeIPv6:
						icmpCode = uint8(decodeUNumber(v))
						foundIcmpTypeCode = true
					}
				}
			}
		}
		if !nd.d.Schema.IsDisabled(schema.ColumnGroupL3L4) && (proto == constants.ProtoICMPv4 || proto == constants.ProtoICMPv6) {
			// ICMP
			if !foundIcmpTypeCode {
				// Some implementations may use source and destination ports, some
				// other only destination port. The following heuristic is safe as
				// the only valid code for type 0 is 0 (echo reply).
				if srcPort == 0 {
					// Use destination port instead (Cisco on NFv5 that still exists
					// today with NFv9 and IPFIX).
					icmpType = uint8(dstPort >> 8)
					icmpCode = uint8(dstPort & 0xff)
				}
				// Unsure how to do the mapping when using source and destination
				// port. Let's ignore.
			}
			if proto == 1 {
				bf.AppendUint(schema.ColumnICMPv4Type, uint64(icmpType))
				bf.AppendUint(schema.ColumnICMPv4Code, uint64(icmpCode))
			} else {
				bf.AppendUint(schema.ColumnICMPv6Type, uint64(icmpType))
				bf.AppendUint(schema.ColumnICMPv6Code, uint64(icmpCode))
			}
		}
		if hasFirstSwitched {
			if version == 9 {
				bf.TimeReceived = uptimeToUnix(ts, sysUptime, firstSwitched)
			} else if systemInit > 0 {
				// IPFIX has no uptime in its header: flowStartSysUpTime is
				// relative to systemInitTimeMilliseconds.
				bf.TimeReceived = uint32((systemInit + firstSwitched) / 1000)
			}
		}
		bf.AppendUint(schema.ColumnEType, uint64(etype))
		if len(mplsLabels) > 0 {
			bf.AppendArrayUInt32(schema.ColumnMPLSLabels, mplsLabels)
		}
		if bf.SamplingRate == 0 {
			bf.SamplingRate = uint64(tao.GetSamplingRate(version, obsDomainID, 0))
		}
		localFinalize := func() {
			if needDecap && !decapOK {
				nd.metrics.errors.WithLabelValues(exporter, "non-encapsulated packet").Inc()
				bf.Undo()
			} else {
				finalize()
			}
		}
		if dir == directionForward && reversePresent == nil {
			localFinalize()
			break
		} else if dir == directionForward {
			localFinalize()
			bf.Reverse()
		} else {
			bf.Reverse()
			localFinalize()
		}
	}
}

func decodeUNumber(b []byte) uint64 {
	l := len(b)
	switch l {
	case 1:
		return uint64(b[0])
	case 2:
		return uint64(b[1]) | uint64(b[0])<<8
	case 3:
		return uint64(b[2]) | uint64(b[1])<<8 | uint64(b[0])<<16
	case 4:
		return uint64(b[3]) | uint64(b[2])<<8 | uint64(b[1])<<16 | uint64(b[0])<<24
	case 5:
		return uint64(b[4]) | uint64(b[3])<<8 | uint64(b[2])<<16 | uint64(b[1])<<24 | uint64(b[0])<<32
	case 6:
		return uint64(b[5]) | uint64(b[4])<<8 | uint64(b[3])<<16 | uint64(b[2])<<24 | uint64(b[1])<<32 | uint64(b[0])<<40
	case 7:
		return uint64(b[6]) | uint64(b[5])<<8 | uint64(b[4])<<16 | uint64(b[3])<<24 | uint64(b[2])<<32 | uint64(b[1])<<40 | uint64(b[0])<<48
	case 8:
		return binary.BigEndian.Uint64(b)
	}
	return 0
}

// uptimeToUnix converts a timestamp expressed as a system uptime in
// milliseconds (like FIRST_SWITCHED) to a Unix timestamp in seconds, using the
// export time in seconds and the system uptime in milliseconds from the packet
// header. The uptime is a 32-bit counter which may wrap.
func uptimeToUnix(exportSecs, sysUptime, uptime uint64) uint32 {
	elapsed := uint64(uint32(sysUptime) - uint32(uptime))
	return uint32((exportSecs*1000 - elapsed) / 1000)
}

// ntpEpochOffset is the number of seconds between the NTP epoch (1900) and the
// Unix epoch (1970).
const ntpEpochOffset = 2_208_988_800

// ntpToUnix converts an IPFIX dateTimeMicroseconds or dateTimeNanoseconds,
// encoded as an NTP timestamp (RFC 7011, section 6.1.9 and 6.1.10), to a Unix
// timestamp in seconds.
func ntpToUnix(ntp uint64) uint32 {
	return uint32((ntp >> 32) - ntpEpochOffset)
}

var (
	allZeroIPv4Bytes = netip.MustParseAddr("0.0.0.0").AsSlice()
	allZeroIPv6Bytes = netip.MustParseAddr("::").AsSlice()
)

func isAllZeroIP(b []byte) bool {
	return len(b) == 4 && bytes.Equal(b, allZeroIPv4Bytes) ||
		len(b) == 16 && bytes.Equal(b, allZeroIPv6Bytes)
}

func decodeIPFromUint32(ipv4 uint32) netip.Addr {
	var ipBytes [4]byte
	binary.BigEndian.PutUint32(ipBytes[:], ipv4)
	return helpers.AddrTo6(netip.AddrFrom4(ipBytes))
}
