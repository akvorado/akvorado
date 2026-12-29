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

// peerKey is the key used to identify a peer
type peerKey struct {
	exporter      netip.AddrPort // exporter IP + source port
	connection    uint64         // unique connection number
	ip            netip.Addr     // peer IP
	ptype         uint8          // peer type
	distinguisher RD             // peer distinguisher
	asn           uint32         // peer ASN
	bgpID         uint32         // peer router ID
}

// peerInfo contains some information attached to a peer.
type peerInfo struct {
	reference          uint32                   // used as a reference in the RIB
	staleUntil         time.Time                // when to remove because it is stale
	marshallingOptions []*bgp.MarshallingOption // decoding option (add-path mostly)
}

// peerToRemove describes a peer queued for batched removal.
type peerToRemove struct {
	reference   uint32 // reference of the peer in the RIB when it was queued
	exporterStr string // exporter the peer belongs to, for metrics
}

// peerKeyFromBMPPeerHeader computes the peer key from the BMP peer header.
func peerKeyFromBMPPeerHeader(exporter netip.AddrPort, connection uint64, header *bmp.BMPPeerHeader) peerKey {
	return peerKey{
		exporter:      exporter,
		connection:    connection,
		ip:            header.PeerAddress,
		ptype:         header.PeerType,
		distinguisher: RD(header.PeerDistinguisher),
		asn:           header.PeerAS,
		bgpID:         binary.BigEndian.Uint32(header.PeerBGPID.AsSlice()),
	}
}

// scheduleStalePeersRemoval schedule the next time a peer should be
// removed. This should be called with the lock held.
func (p *Provider) scheduleStalePeersRemoval(after time.Time) {
	var next time.Time
	for _, pinfo := range p.peers {
		if pinfo.staleUntil.IsZero() || !pinfo.staleUntil.After(after) {
			continue
		}
		if next.IsZero() || pinfo.staleUntil.Before(next) {
			next = pinfo.staleUntil
		}
	}
	if next.IsZero() {
		p.r.Debug().Msg("no stale peer")
		p.staleTimer.Stop()
	} else {
		p.r.Debug().Msgf("next removal for stale peer scheduled on %s", next)
		p.staleTimer.Reset(p.d.Clock.Until(next))
	}
}

// removeStalePeers remove the stale peers.
func (p *Provider) removeStalePeers() {
	start := p.d.Clock.Now()
	p.r.Debug().Msg("remove stale peers")
	p.mu.Lock()
	defer p.mu.Unlock()
	for pkey, pinfo := range p.peers {
		if pinfo.staleUntil.IsZero() || pinfo.staleUntil.After(start) {
			continue
		}
		p.removePeer(pkey, "stale")
	}
	p.scheduleStalePeersRemoval(start)
}

func (p *Provider) addPeer(pkey peerKey) *peerInfo {
	p.lastPeerReference++
	if p.lastPeerReference == 0 {
		// This is a very unlikely event, but we don't
		// have anything better. Let's crash (and
		// hopefully be restarted).
		p.r.Fatal().Msg("too many peer up events")
		go p.Stop()
	}
	pinfo := &peerInfo{
		reference: p.lastPeerReference,
	}
	p.peers[pkey] = pinfo
	return pinfo
}

func (p *Provider) cancelRemovePeer(pkey peerKey) bool {
	p.muPeersToRemove.Lock()
	defer p.muPeersToRemove.Unlock()
	if _, found := p.peersToRemove[pkey]; found {
		delete(p.peersToRemove, pkey)
		if len(p.peersToRemove) == 0 {
			p.removePeersTimer.Stop()
		}
		return true
	}
	return false
}

// removePeer queues a peer for removal. Its routes are flushed from the
// RIB later, in batch, by removePeers. This should be called with the
// lock held.
func (p *Provider) removePeer(pkey peerKey, reason string) {
	pinfo, ok := p.peers[pkey]
	if !ok {
		return
	}

	exporterStr := pkey.exporter.Addr().Unmap().String()
	peerStr := pkey.ip.Unmap().String()
	p.r.Info().Msgf("remove peer %s for exporter %s (reason: %s)", peerStr, exporterStr, reason)

	p.muPeersToRemove.Lock()
	defer p.muPeersToRemove.Unlock()
	// (Re)start the timer if the queue was empty
	if len(p.peersToRemove) == 0 {
		p.removePeersTimer.Reset(10 * time.Second)
	}
	p.peersToRemove[pkey] = peerToRemove{
		reference:   pinfo.reference,
		exporterStr: exporterStr,
	}
}

// removePeers flushes the peers queued for removal.
func (p *Provider) removePeers() {
	p.muRemovePeers.Lock()
	defer p.muRemovePeers.Unlock()

	start := p.d.Clock.Now()
	defer func() {
		p.metrics.locked.WithLabelValues("peer-removal").Observe(
			p.d.Clock.Now().Sub(start).Seconds())
	}()

	p.mu.Lock()
	p.muPeersToRemove.Lock()
	p.removePeersTimer.Stop()
	queued := p.peersToRemove
	p.peersToRemove = make(map[peerKey]peerToRemove, len(queued))
	p.muPeersToRemove.Unlock()
	if len(queued) == 0 {
		p.mu.Unlock()
		return
	}

	exporterCounts := make(map[string]float64)
	peers := make([]uint32, 0, len(queued))

	for pkey, queuedPeer := range queued {
		delete(p.peers, pkey)
		exporterCounts[queuedPeer.exporterStr]++
		peers = append(peers, queuedPeer.reference)
	}
	p.mu.Unlock()

	routesRemoved, prefixesRemoved := p.rib.FlushPeer(peers)

	// FlushPeer does not separate removed routes and prefixes by exporter, so
	// they can only be assigned if all peers were from a single exporter.
	exporterStr := "batched"
	if len(exporterCounts) == 1 {
		for e := range exporterCounts {
			exporterStr = e
		}
	}
	p.metrics.routes.WithLabelValues(exporterStr).Sub(float64(routesRemoved))
	p.metrics.prefixesRemoved.WithLabelValues(exporterStr).Add(float64(prefixesRemoved))
	for exporter, count := range exporterCounts {
		p.metrics.peers.WithLabelValues(exporter).Sub(count)
		p.metrics.peerRemovalDone.WithLabelValues(exporter).Add(count)
	}
}

// markConnectionAsStale marks all peers from a connection as stale.
func (p *Provider) markConnectionAsStale(connection uint64, until time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for pkey, pinfo := range p.peers {
		if pkey.connection != connection {
			continue
		}
		pinfo.staleUntil = until
	}
	p.scheduleStalePeersRemoval(p.d.Clock.Now())
}

// handlePeerDownNotification handles a peer-down notification by
// removing the peer.
func (p *Provider) handlePeerDownNotification(pkey peerKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, ok := p.peers[pkey]
	if !ok {
		p.r.Info().Msgf("received peer down from exporter %s for peer %s, but no peer up",
			pkey.exporter.Addr().Unmap().String(),
			pkey.ip.Unmap().String())
		return
	}
	p.removePeer(pkey, "down")
}

// handleConnectionDown handles a disconnect or a session termination
// by marking all associated peers as stale.
func (p *Provider) handleConnectionDown(connection uint64) {
	until := p.d.Clock.Now().Add(p.config.Keep)
	p.markConnectionAsStale(connection, until)
}

// handleConnectionUp handles the connection from a new exporter.
func (p *Provider) handleConnectionUp(exporter netip.AddrPort) {
	exporterStr := exporter.Addr().Unmap().String()
	// Do not set to 0, exporterStr may cover several exporters.
	p.metrics.peers.WithLabelValues(exporterStr).Add(0)
	p.metrics.routes.WithLabelValues(exporterStr).Add(0)
	p.metrics.prefixesAdded.WithLabelValues(exporterStr).Add(0)
	p.metrics.prefixesRemoved.WithLabelValues(exporterStr).Add(0)
	p.metrics.prefixesUpdated.WithLabelValues(exporterStr).Add(0)
}

// handlePeerUpNotification handles a new peer.
func (p *Provider) handlePeerUpNotification(pkey peerKey, body *bmp.BMPPeerUpNotification) {
	if body.ReceivedOpenMsg == nil || body.SentOpenMsg == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()

	exporterStr := pkey.exporter.Addr().Unmap().String()
	peerStr := pkey.ip.Unmap().String()
	pinfo, ok := p.peers[pkey]
	if ok {
		if !p.cancelRemovePeer(pkey) {
			p.r.Info().Msgf("received extra peer up from exporter %s for peer %s",
				exporterStr, peerStr)
		} else {
			pinfo.staleUntil = time.Time{}
		}
	} else {
		// Peer does not exist at all
		p.metrics.peers.WithLabelValues(exporterStr).Inc()
		pinfo = p.addPeer(pkey)
	}

	// Check for ADD-PATH support.
	receivedAddPath := map[bgp.Family]bgp.BGPAddPathMode{}
	received, _ := body.ReceivedOpenMsg.Body.(*bgp.BGPOpen)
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
	sent, _ := body.SentOpenMsg.Body.(*bgp.BGPOpen)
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

	p.r.Debug().
		Str("addpath", fmt.Sprintf("%s", addPathOption)).
		Msgf("new peer %s from exporter %s", peerStr, exporterStr)
}

func (p *Provider) handleRouteMonitoring(pkey peerKey, body *bmp.BMPRouteMonitoring) {
	// We expect to have a BGP update message
	if body.BGPUpdate == nil || body.BGPUpdate.Body == nil {
		return
	}
	update, ok := body.BGPUpdate.Body.(*bgp.BGPUpdate)
	if !ok {
		return
	}

	// Ignore this peer if this is a L3VPN and it does not have
	// the right RD.
	if pkey.ptype == bmp.BMP_PEER_TYPE_L3VPN && !p.isAcceptedRD(pkey.distinguisher) {
		return
	}

	exporterStr := pkey.exporter.Addr().Unmap().String()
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
				for idx, c := range attr.Values {
					rta.largeCommunities[idx] = *c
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

	p.mu.Lock()
	pinfo, ok := p.peers[pkey]
	if ok {
		p.cancelRemovePeer(pkey)
	} else {
		// We may have missed the peer down notification?
		p.r.Info().Msgf("received route monitoring from exporter %s for peer %s, but no peer up",
			exporterStr, peerStr)
		p.metrics.peers.WithLabelValues(exporterStr).Inc()
		pinfo = p.addPeer(pkey)
	}
	peerRef := pinfo.reference
	p.mu.Unlock()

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
			added, isNew := p.rib.AddRoute(pfx, rawRoute{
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
			removed, prefixRemoved := p.rib.RemoveRoute(pfx, rawRoute{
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
				added, isNew := p.rib.AddRoute(pfx, rawRoute{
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
				removed, prefixRemoved := p.rib.RemoveRoute(pfx, rawRoute{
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
