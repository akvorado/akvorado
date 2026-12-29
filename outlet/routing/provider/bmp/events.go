// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"time"

	"akvorado/common/helpers"

	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
	"github.com/osrg/gobgp/v4/pkg/packet/bmp"
)

// peerKey is the key used to identify a peer of a connection
type peerKey struct {
	ip            netip.Addr // peer IP
	ptype         uint8      // peer type
	distinguisher RD         // peer distinguisher
	asn           uint32     // peer ASN
	bgpID         uint32     // peer router ID
}

// peerInfo contains some information attached to a peer.
type peerInfo struct {
	reference          uint32                   // used as a reference in the RIB
	pendingFamilies    map[bgp.Family]struct{}  // families without End-of-RIB yet
	marshallingOptions []*bgp.MarshallingOption // decoding option (add-path mostly)
}

// peerKeyFromBMPPeerHeader computes the peer key from the BMP peer header.
func peerKeyFromBMPPeerHeader(header *bmp.BMPPeerHeader) peerKey {
	return peerKey{
		ip:            header.PeerAddress,
		ptype:         header.PeerType,
		distinguisher: RD(header.PeerDistinguisher),
		asn:           header.PeerAS,
		bgpID:         binary.BigEndian.Uint32(header.PeerBGPID.AsSlice()),
	}
}

// addPeer adds a peer to a connection.
func (p *Provider) addPeer(c *connection, pkey peerKey) *peerInfo {
	c.lastPeerReference++
	pinfo := &peerInfo{reference: c.lastPeerReference}
	c.peers[pkey] = pinfo
	p.mu.Lock()
	c.hasPeers = true
	p.mu.Unlock()
	p.metrics.peers.WithLabelValues(c.exporterStr).Inc()
	return pinfo
}

// handlePeerDownNotification handles a peer-down notification by
// removing the peer.
func (p *Provider) handlePeerDownNotification(c *connection, pkey peerKey) {
	peerStr := pkey.ip.Unmap().String()
	pinfo, ok := c.peers[pkey]
	if !ok {
		p.r.Info().Msgf("received peer down from exporter %s for peer %s, but no peer up",
			c.exporterStr, peerStr)
		return
	}
	p.r.Info().Msgf("remove peer %s for exporter %s", peerStr, c.exporterStr)
	start := time.Now()
	routesRemoved, prefixesRemoved := c.rib.FlushPeer(pinfo.reference)
	p.metrics.locked.WithLabelValues("peer-removal").Observe(
		time.Since(start).Seconds())
	delete(c.peers, pkey)
	p.metrics.routes.WithLabelValues(c.exporterStr).Sub(float64(routesRemoved))
	p.metrics.prefixesRemoved.WithLabelValues(c.exporterStr).Add(float64(prefixesRemoved))
	p.metrics.peers.WithLabelValues(c.exporterStr).Dec()
	p.metrics.peerRemovalDone.WithLabelValues(c.exporterStr).Inc()
	p.updateReadiness(c)
	p.updateFallback(c)
}

// handleConnectionUp initializes the metrics for a new connection.
func (p *Provider) handleConnectionUp(c *connection) {
	// Do not set to 0, the routes of the previous connection may still be there.
	p.metrics.peers.WithLabelValues(c.exporterStr).Add(0)
	p.metrics.routes.WithLabelValues(c.exporterStr).Add(0)
	p.metrics.prefixesAdded.WithLabelValues(c.exporterStr).Add(0)
	p.metrics.prefixesRemoved.WithLabelValues(c.exporterStr).Add(0)
	p.metrics.prefixesUpdated.WithLabelValues(c.exporterStr).Add(0)
}

// expectedFamilies returns the families a peer should send an End-of-RIB for.
func expectedFamilies(sent, received *bgp.BGPOpen) map[bgp.Family]struct{} {
	families := func(open *bgp.BGPOpen) map[bgp.Family]struct{} {
		result := map[bgp.Family]struct{}{}
		for _, param := range open.OptParams {
			if param, ok := param.(*bgp.OptionParameterCapability); ok {
				for _, capability := range param.Capability {
					if capability, ok := capability.(*bgp.CapMultiProtocol); ok {
						result[capability.CapValue] = struct{}{}
					}
				}
			}
		}
		if len(result) == 0 {
			result[bgp.RF_IPv4_UC] = struct{}{}
		}
		return result
	}
	sentFamilies := families(sent)
	receivedFamilies := families(received)
	result := map[bgp.Family]struct{}{}
	// Only the families stored in the RIB
	for _, family := range []bgp.Family{
		bgp.RF_IPv4_UC, bgp.RF_IPv6_UC,
		bgp.RF_IPv4_MPLS, bgp.RF_IPv6_MPLS,
		bgp.RF_IPv4_VPN, bgp.RF_IPv6_VPN,
		bgp.RF_EVPN,
	} {
		_, isSent := sentFamilies[family]
		_, isReceived := receivedFamilies[family]
		if isSent && isReceived {
			result[family] = struct{}{}
		}
	}
	return result
}

// handlePeerUpNotification handles a new peer.
func (p *Provider) handlePeerUpNotification(c *connection, pkey peerKey, body *bmp.BMPPeerUpNotification) {
	if body.ReceivedOpenMsg == nil || body.SentOpenMsg == nil {
		return
	}
	received, ok := body.ReceivedOpenMsg.Body.(*bgp.BGPOpen)
	if !ok {
		return
	}
	sent, ok := body.SentOpenMsg.Body.(*bgp.BGPOpen)
	if !ok {
		return
	}
	peerStr := pkey.ip.Unmap().String()
	pinfo, ok := c.peers[pkey]
	if ok {
		p.r.Info().Msgf("received extra peer up from exporter %s for peer %s",
			c.exporterStr, peerStr)
	} else {
		// Peer does not exist at all
		pinfo = p.addPeer(c, pkey)
	}

	// Check for ADD-PATH support.
	receivedAddPath := map[bgp.Family]bgp.BGPAddPathMode{}
	for _, param := range received.OptParams {
		switch param := param.(type) {
		case *bgp.OptionParameterCapability:
			for _, capability := range param.Capability {
				switch capability := capability.(type) {
				case *bgp.CapAddPath:
					for _, tuple := range capability.Tuples {
						receivedAddPath[tuple.Family] = tuple.Mode
					}
				}
			}
		}
	}
	addPathOption := map[bgp.Family]bgp.BGPAddPathMode{}
	for _, param := range sent.OptParams {
		switch param := param.(type) {
		case *bgp.OptionParameterCapability:
			for _, capability := range param.Capability {
				switch capability := capability.(type) {
				case *bgp.CapAddPath:
					for _, sent := range capability.Tuples {
						receivedMode := receivedAddPath[sent.Family]
						if receivedMode == bgp.BGP_ADD_PATH_BOTH || receivedMode == bgp.BGP_ADD_PATH_SEND {
							if sent.Mode == bgp.BGP_ADD_PATH_BOTH || sent.Mode == bgp.BGP_ADD_PATH_RECEIVE {
								// We have at least the receive mode. We only do decoding.
								addPathOption[sent.Family] = bgp.BGP_ADD_PATH_RECEIVE
							}
						}
					}
				}
			}
		}
	}
	pinfo.marshallingOptions = []*bgp.MarshallingOption{{AddPath: addPathOption}}
	pinfo.pendingFamilies = expectedFamilies(sent, received)
	p.updateReadiness(c)

	p.r.Debug().
		Str("addpath", fmt.Sprintf("%s", addPathOption)).
		Msgf("new peer %s from exporter %s", peerStr, c.exporterStr)
}

func (p *Provider) handleRouteMonitoring(c *connection, pkey peerKey, body *bmp.BMPRouteMonitoring) {
	// We expect to have a BGP update message
	if body.BGPUpdate == nil || body.BGPUpdate.Body == nil {
		return
	}
	update, ok := body.BGPUpdate.Body.(*bgp.BGPUpdate)
	if !ok {
		return
	}

	// This should be done before filtering routes.
	if isEOR, family := update.IsEndOfRib(); isEOR {
		if pinfo, ok := c.peers[pkey]; ok {
			delete(pinfo.pendingFamilies, family)
		}
		p.updateReadiness(c)
	}

	// Ignore this peer if this is a L3VPN and it does not have
	// the right RD.
	if pkey.ptype == bmp.BMP_PEER_TYPE_L3VPN && !p.isAcceptedRD(pkey.distinguisher) {
		return
	}

	exporterStr := c.exporterStr
	peerStr := pkey.ip.Unmap().String()

	var nh netip.Addr
	var rta routeAttributes
	hasAcceptedRT := false
	hasAnyRT := false
	for _, attr := range update.PathAttributes {
		switch attr := attr.(type) {
		case *bgp.PathAttributeNextHop:
			nh = helpers.AddrTo6(attr.Value)
		case *bgp.PathAttributeAsPath:
			if p.config.CollectASNs || p.config.CollectASPaths {
				rta.asPath = asPathFlat(attr)
			}
		case *bgp.PathAttributeCommunities:
			if p.config.CollectCommunities {
				rta.communities = attr.Value
			}
		case *bgp.PathAttributeLargeCommunities:
			if p.config.CollectCommunities {
				rta.largeCommunities = make([]bgp.LargeCommunity, len(attr.Values))
				for idx, community := range attr.Values {
					rta.largeCommunities[idx] = *community
				}
			}
		case *bgp.PathAttributeExtendedCommunities:
			if len(p.acceptedRTs) > 0 {
				for _, ec := range attr.Value {
					if rt, ok := RTFromExtendedCommunity(ec); ok {
						hasAnyRT = true
						if _, ok := p.acceptedRTs[rt]; ok {
							hasAcceptedRT = true
							break
						}
					}
				}
			}
		}
	}
	if len(p.acceptedRTs) > 0 && !hasAcceptedRT {
		if hasAnyRT {
			return
		}
		// No RT in the update: accept if 0 is in the accepted list.
		if _, ok := p.acceptedRTs[0]; !ok {
			return
		}
	}
	// If no AS path, consider the peer AS as the origin AS,
	// otherwise the last AS.
	if p.config.CollectASNs {
		if path := rta.asPath; len(path) == 0 {
			rta.asn = pkey.asn
		} else {
			rta.asn = path[len(path)-1]
		}
	}
	if !p.config.CollectASPaths {
		rta.asPath = nil
	}

	pinfo, ok := c.peers[pkey]
	if !ok {
		// We may have missed the peer down notification?
		p.r.Info().Msgf("received route monitoring from exporter %s for peer %s, but no peer up",
			exporterStr, peerStr)
		pinfo = p.addPeer(c, pkey)
	}
	peerRef := pinfo.reference

	routesAdded := 0
	routesRemoved := 0
	prefixesAdded := 0
	prefixesRemoved := 0
	prefixesUpdated := 0

	// Regular NLRI and withdrawn routes
	if pkey.ptype == bmp.BMP_PEER_TYPE_L3VPN || p.isAcceptedRD(0) {
		// We know we have IPv4 NLRI
		for _, path := range update.NLRI {
			v4UCPrefix, ok := path.NLRI.(*bgp.IPAddrPrefix)
			if !ok {
				continue
			}
			pfx := helpers.PrefixTo6(v4UCPrefix.Prefix)
			added, isNew := c.rib.AddRoute(pfx, rawRoute{
				peer: peerRef,
				nlri: nlri{
					family: bgp.RF_IPv4_UC,
					path:   path.ID,
					rd:     pkey.distinguisher,
				},
				nextHop:    nextHop(nh),
				attributes: rta,
				prefixLen:  uint8(pfx.Bits()),
			})
			routesAdded += added
			if isNew {
				prefixesAdded++
			} else {
				prefixesUpdated++
			}
		}
		for _, path := range update.WithdrawnRoutes {
			v4UCPrefix, ok := path.NLRI.(*bgp.IPAddrPrefix)
			if !ok {
				continue
			}
			pfx := helpers.PrefixTo6(v4UCPrefix.Prefix)
			removed, prefixRemoved := c.rib.RemoveRoute(pfx, rawRoute{
				peer: peerRef,
				nlri: nlri{
					family: bgp.RF_IPv4_UC,
					path:   path.ID,
					rd:     pkey.distinguisher,
				},
			})
			routesRemoved += removed
			if prefixRemoved {
				prefixesRemoved++
			}
		}
	}

	// MP reach and unreach NLRI
	for _, attr := range update.PathAttributes {
		var paths []bgp.PathNLRI
		var family bgp.Family
		switch attr := attr.(type) {
		case *bgp.PathAttributeMpReachNLRI:
			nh = helpers.AddrTo6(attr.Nexthop)
			paths = attr.Value
			family = bgp.NewFamily(attr.AFI, attr.SAFI)
		case *bgp.PathAttributeMpUnreachNLRI:
			paths = attr.Value
			family = bgp.NewFamily(attr.AFI, attr.SAFI)
		}
		for _, path := range paths {
			var pfx netip.Prefix
			var rd RD
			switch nlri := path.NLRI.(type) {
			case *bgp.IPAddrPrefix:
				pfx = helpers.PrefixTo6(nlri.Prefix)
				rd = pkey.distinguisher
			case *bgp.LabeledIPAddrPrefix:
				pfx = helpers.PrefixTo6(nlri.Prefix)
				rd = pkey.distinguisher
			case *bgp.LabeledVPNIPAddrPrefix:
				pfx = helpers.PrefixTo6(nlri.Prefix)
				rd = RDFromRouteDistinguisherInterface(nlri.RD)
			case *bgp.EVPNNLRI:
				switch route := nlri.RouteTypeData.(type) {
				case *bgp.EVPNIPPrefixRoute:
					pfx = helpers.PrefixTo6(netip.PrefixFrom(route.IPPrefix, int(route.IPPrefixLength)))
					rd = RDFromRouteDistinguisherInterface(route.RD)
				}
			default:
				p.metrics.ignoredNlri.WithLabelValues(exporterStr, family.String()).Inc()
				continue
			}
			if !pfx.IsValid() {
				p.metrics.ignoredNlri.WithLabelValues(exporterStr, family.String()).Inc()
				continue
			}
			if pkey.ptype != bmp.BMP_PEER_TYPE_L3VPN && !p.isAcceptedRD(rd) {
				continue
			}
			switch attr.(type) {
			case *bgp.PathAttributeMpReachNLRI:
				added, isNew := c.rib.AddRoute(pfx, rawRoute{
					peer: peerRef,
					nlri: nlri{
						family: family,
						rd:     rd,
						path:   path.ID,
					},
					nextHop:    nextHop(nh),
					attributes: rta,
					prefixLen:  uint8(pfx.Bits()),
				})
				routesAdded += added
				if isNew {
					prefixesAdded++
				} else {
					prefixesUpdated++
				}
			case *bgp.PathAttributeMpUnreachNLRI:
				removed, prefixRemoved := c.rib.RemoveRoute(pfx, rawRoute{
					peer: peerRef,
					nlri: nlri{
						family: family,
						rd:     rd,
						path:   path.ID,
					},
				})
				routesRemoved += removed
				if prefixRemoved {
					prefixesRemoved++
				}
			}
		}
	}

	if prefixesAdded > 0 || prefixesRemoved > 0 {
		p.updateFallback(c)
	}

	p.metrics.routes.WithLabelValues(exporterStr).Add(float64(routesAdded - routesRemoved))
	p.metrics.prefixesAdded.WithLabelValues(exporterStr).Add(float64(prefixesAdded))
	p.metrics.prefixesRemoved.WithLabelValues(exporterStr).Add(float64(prefixesRemoved))
	p.metrics.prefixesUpdated.WithLabelValues(exporterStr).Add(float64(prefixesUpdated))
}

func (p *Provider) isAcceptedRD(rd RD) bool {
	if len(p.acceptedRDs) == 0 {
		return true
	}
	_, ok := p.acceptedRDs[rd]
	return ok
}
