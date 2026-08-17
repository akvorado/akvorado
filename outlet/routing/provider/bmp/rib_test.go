// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"testing"
	"unsafe"

	"akvorado/common/helpers"

	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
)

func TestLargeCommunitiesAlign(t *testing.T) {
	largeCommunities := []bgp.LargeCommunity{
		{ASN: 1, LocalData1: 2, LocalData2: 3},
		{ASN: 4, LocalData1: 5, LocalData2: 6},
	}
	first := unsafe.Pointer(&largeCommunities[0])
	second := unsafe.Pointer(&largeCommunities[1])
	diff := uintptr(second) - uintptr(first)
	if diff != 12 {
		t.Errorf("Alignment error for large community slices. Got %d, expected 12",
			diff)
	}

	// Also check other stuff we think are true about "unsafe"
	if unsafe.Sizeof(largeCommunities[0]) != 12 {
		t.Errorf("Large community size: got %d, expected 12", unsafe.Sizeof(largeCommunities[0]))
	}
	const _ = unsafe.Sizeof(largeCommunities[0])
}

func TestRTAEqual(t *testing.T) {
	cases := []struct {
		pos   helpers.Pos
		rta1  routeAttributes
		rta2  routeAttributes
		equal bool
	}{
		{helpers.Mark(), routeAttributes{asn: 2038}, routeAttributes{asn: 2038}, true},
		{helpers.Mark(), routeAttributes{asn: 2038}, routeAttributes{asn: 2039}, false},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{}},
			routeAttributes{asn: 2038},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{}},
			routeAttributes{asn: 2039},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, communities: []uint32{}},
			routeAttributes{asn: 2038},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, communities: []uint32{}},
			routeAttributes{asn: 2039},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{}},
			routeAttributes{asn: 2038},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{}},
			routeAttributes{asn: 2039},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3}},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 0}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 4}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4}},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34}},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34}},
			routeAttributes{asn: 2038, asPath: []uint32{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 35}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300, 400}},
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300, 400}},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300, 400}},
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300, 402}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300}},
			routeAttributes{asn: 2038, communities: []uint32{100, 200, 300, 400}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			true,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 8}}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 4}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			false,
		},
		{
			helpers.Mark(),
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}}},
			routeAttributes{asn: 2038, largeCommunities: []bgp.LargeCommunity{{ASN: 1, LocalData1: 2, LocalData2: 3}, {ASN: 3, LocalData1: 4, LocalData2: 5}, {ASN: 5, LocalData1: 6, LocalData2: 7}}},
			false,
		},
	}

	for _, tc := range cases {
		equal := tc.rta1.Equal(tc.rta2)
		if equal && !tc.equal {
			t.Errorf("%s%+v == %+v", tc.pos, tc.rta1, tc.rta2)
		} else if !equal && tc.equal {
			t.Errorf("%s%+v != %+v", tc.pos, tc.rta1, tc.rta2)
		} else {
			equal := tc.rta1.Hash() == tc.rta2.Hash()
			if equal && !tc.equal {
				t.Errorf("%s%+v.hash == %+v.hash", tc.pos, tc.rta1, tc.rta2)
			} else if !equal && tc.equal {
				t.Errorf("%s%+v.hash != %+v.hash", tc.pos, tc.rta1, tc.rta2)
			}
		}
	}
}

func TestRemoveRoutes(t *testing.T) {
	addRoute := func(r *rib, peer uint32) {
		r.AddRoute(netip.MustParsePrefix("::ffff:192.168.144.0/120"), rawRoute{
			peer:       peer,
			nlri:       nlri{family: bgp.RF_IPv4_UC, path: 1},
			nextHop:    nextHop(netip.MustParseAddr("::ffff:198.51.100.8")),
			attributes: routeAttributes{asn: 65300},
			prefixLen:  96 + 24,
		})
	}
	t.Run("only route", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		count, empty := rs.removeRoutes(idx, func(route) bool { return true }, true)
		if !empty {
			t.Error("removeRoutes() should have removed all routes from node")
		}
		if count != 1 {
			t.Error("removeRoutes() should have removed 1 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})

	t.Run("first route", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		addRoute(r, 11)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		r2 := rs.routes[makeRouteKey(idx, 1)]
		count, empty := rs.removeRoutes(idx, func(r route) bool { return r.peer == 10 }, true)
		if empty {
			t.Error("removeRoutes() should not have removed all routes from node")
		}
		if count != 1 {
			t.Error("removeRoutes() should have removed 1 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{
			makeRouteKey(idx, 0): r2,
		}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})

	t.Run("second route", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		addRoute(r, 11)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		r1 := rs.routes[makeRouteKey(idx, 0)]
		count, empty := rs.removeRoutes(idx, func(r route) bool { return r.peer == 11 }, true)
		if empty {
			t.Error("removeRoutes() should not have removed all routes from node")
		}
		if count != 1 {
			t.Error("removeRoutes() should have removed 1 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{
			makeRouteKey(idx, 0): r1,
		}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})
	t.Run("middle route", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		addRoute(r, 11)
		addRoute(r, 12)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		r1 := rs.routes[makeRouteKey(idx, 0)]
		r3 := rs.routes[makeRouteKey(idx, 2)]
		count, empty := rs.removeRoutes(idx, func(r route) bool { return r.peer == 11 }, true)
		if empty {
			t.Error("removeRoutes() should not have removed all routes from node")
		}
		if count != 1 {
			t.Error("removeRoutes() should have removed 1 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{
			makeRouteKey(idx, 0): r1,
			makeRouteKey(idx, 1): r3,
		}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})
	t.Run("one route out of two", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		addRoute(r, 11)
		addRoute(r, 12)
		addRoute(r, 13)
		addRoute(r, 14)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		r2 := rs.routes[makeRouteKey(idx, 1)]
		r4 := rs.routes[makeRouteKey(idx, 3)]
		count, empty := rs.removeRoutes(idx, func(r route) bool { return r.peer%2 == 0 }, false)
		if empty {
			t.Error("removeRoutes() should not have removed all routes from node")
		}
		if count != 3 {
			t.Error("removeRoutes() should have removed 3 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{
			makeRouteKey(idx, 0): r2,
			makeRouteKey(idx, 1): r4,
		}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})

	t.Run("all routes", func(t *testing.T) {
		r := newRIB(1)
		rs := r.shards[0]
		addRoute(r, 10)
		addRoute(r, 11)
		addRoute(r, 12)
		addRoute(r, 13)
		addRoute(r, 14)
		ref, _ := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
		idx := ref.idx
		count, empty := rs.removeRoutes(idx, func(route) bool { return true }, false)
		if !empty {
			t.Error("removeRoutes() should have removed all routes from node")
		}
		if count != 5 {
			t.Error("removeRoutes() should have removed 5 route")
		}
		if diff := helpers.Diff(rs.routes, map[routeKey]route{}); diff != "" {
			t.Errorf("removeRoutes() (-got, +want):\n%s", diff)
		}
	})
}

func TestRIBStalePrefixIndex(t *testing.T) {
	r := newRIB(1)
	rs := r.shards[0]

	routeFor := func(peer uint32) rawRoute {
		return rawRoute{
			peer:       peer,
			nlri:       nlri{family: bgp.RF_IPv4_UC, path: 1},
			nextHop:    nextHop(netip.MustParseAddr("::ffff:198.51.100.8")),
			attributes: routeAttributes{asn: 65300},
			prefixLen:  96 + 24,
		}
	}
	pPrefix := netip.MustParsePrefix("::ffff:192.168.144.0/120")
	qPrefix := netip.MustParsePrefix("::ffff:10.1.2.0/120")

	// Add prefix P and snapshot its reference, as a reader's lookup would.
	r.AddRoute(pPrefix, routeFor(10))
	staleRef, ok := r.tree.Load().Lookup(netip.MustParseAddr("192.168.144.10"))
	if !ok {
		t.Fatal("Lookup() did not find the just-added prefix")
	}

	// Withdraw P, then add a different prefix Q.
	r.RemoveRoute(pPrefix, routeFor(10))
	r.AddRoute(qPrefix, routeFor(20))
	newRef, ok := r.tree.Load().Lookup(netip.MustParseAddr("10.1.2.10"))
	if !ok {
		t.Fatal("Lookup() did not find the recycled prefix")
	}
	if diff := helpers.Diff(newRef.idx, staleRef.idx); diff != "" {
		t.Fatalf("index was not recycled (-got, +want):\n%s", diff)
	}

	// The recycled index now holds Q's route.
	recycled, ok := rs.routes[makeRouteKey(staleRef.idx, 0)]
	if !ok {
		t.Fatal("recycled index has no route")
	}
	if diff := helpers.Diff(recycled.peer, uint32(20)); diff != "" {
		t.Fatalf("recycled route peer (-got, +want):\n%s", diff)
	}

	// The generation guard must reject the stale reference and accept the fresh one.
	if rs.generations[staleRef.idx.localIdx()] == staleRef.gen {
		t.Errorf("stale prefixRef not rejected by generation guard %d",
			staleRef.gen)
	}
	if diff := helpers.Diff(rs.generations[newRef.idx.localIdx()], newRef.gen); diff != "" {
		t.Errorf("fresh prefixRef rejected by generation guard (-got, +want):\n%s", diff)
	}
}

func TestRIBHarness(t *testing.T) {
	for run := range 5 {
		random := rand.New(rand.NewPCG(uint64(run), 0))
		run++

		// Ramp up the test
		totalExporters := run
		peerPerExporter := 1 + run/2
		maxInitialRoutePerPeer := 500 * run
		maxRemovedRoutePerPeer := 100 * run
		maxReaddedRoutePerPeer := 50 * run
		t.Logf("Run %d. Exporters=%d, Peers=%d, Initial=max %d, Removed=max %d, Readded=max %d",
			run, totalExporters, peerPerExporter,
			maxInitialRoutePerPeer, maxRemovedRoutePerPeer, maxReaddedRoutePerPeer)

		r := newRIB(16)
		type lookup struct {
			peer    uint32
			addr    netip.Addr
			nextHop netip.Addr
			rd      RD
			asn     uint32
			removed bool
			comment string
		}
		// We store all lookups that should succeed
		lookups := []lookup{}
		removeLookup := func(lookup lookup, comment string) {
			for idx := range lookups {
				if lookups[idx].peer != lookup.peer {
					continue
				}
				if lookups[idx].addr != lookup.addr || lookups[idx].rd != lookup.rd {
					continue
				}
				if lookups[idx].removed {
					continue
				}
				lookups[idx].removed = true
				lookups[idx].comment = fmt.Sprintf("%s; %s", lookups[idx].comment, comment)
				break
			}
		}

		peers := []uint32{}
		for i := range totalExporters {
			for j := range peerPerExporter {
				peer := uint32((i << 16) + int(j))
				peers = append(peers, peer)
				toAdd := random.IntN(maxInitialRoutePerPeer)
				added := 0
				for range toAdd {
					lookup := lookup{
						peer: peer,
						addr: netip.MustParseAddr(fmt.Sprintf("2001:db8:f:%x::",
							random.IntN(300))),
						nextHop: netip.MustParseAddr(
							fmt.Sprintf("2001:db8:c::%x", random.IntN(500))),
						rd:      RD(random.IntN(3)),
						asn:     uint32(random.IntN(1000)),
						comment: "added during first pass",
					}
					routesAdded, _ := r.AddRoute(netip.PrefixFrom(lookup.addr, 64), rawRoute{
						peer:       peer,
						nlri:       nlri{rd: lookup.rd},
						nextHop:    nextHop(lookup.nextHop),
						attributes: routeAttributes{asn: lookup.asn},
						prefixLen:  64,
					})
					added += routesAdded
					removeLookup(lookup, fmt.Sprintf("erased by NH: %s, ASN: %d", lookup.nextHop, lookup.asn))
					lookups = append(lookups, lookup)
				}
				t.Logf("Run %d: added = %d/%d", run, added, toAdd)

				toRemove := random.IntN(maxRemovedRoutePerPeer)
				removed := 0
				for range toRemove {
					prefix := netip.MustParseAddr(fmt.Sprintf("2001:db8:f:%x::",
						random.IntN(300)))
					rd := RD(random.IntN(4))
					routesRemoved, _ := r.RemoveRoute(netip.PrefixFrom(prefix, 64), rawRoute{
						peer: peer,
						nlri: nlri{rd: rd},
					})
					removed += routesRemoved
					removeLookup(lookup{
						peer: peer,
						addr: prefix,
						rd:   rd,
					}, "removed during second pass")
				}
				t.Logf("Run %d: removed = %d/%d", run, removed, toRemove)

				toAdd = random.IntN(maxReaddedRoutePerPeer)
				added = 0
				for range toAdd {
					lookup := lookup{
						peer: peer,
						addr: netip.MustParseAddr(fmt.Sprintf("2001:db8:f:%x::",
							random.IntN(300))),
						nextHop: netip.MustParseAddr(
							fmt.Sprintf("2001:db8:c::%x", random.Uint32()%500)),
						asn:     uint32(random.IntN(1010)),
						comment: "added during third pass",
					}
					routesAdded, _ := r.AddRoute(netip.PrefixFrom(lookup.addr, 64), rawRoute{
						peer:       peer,
						nlri:       nlri{},
						nextHop:    nextHop(lookup.nextHop),
						attributes: routeAttributes{asn: lookup.asn},
						prefixLen:  64,
					})
					added += routesAdded
					removeLookup(lookup, fmt.Sprintf("erased by NH: %s, ASN: %d", lookup.nextHop, lookup.asn))
					lookups = append(lookups, lookup)
				}
				t.Logf("Run %d: readedd = %d/%d", run, added, toAdd)
			}
		}

		removed := 0
		for _, lookup := range lookups {
			if lookup.removed {
				removed++
				continue
			}
			// Find prefix in tree
			ref, ok := r.tree.Load().Lookup(lookup.addr)
			if !ok {
				t.Errorf("cannot find %s for %d",
					lookup.addr, lookup.peer)
				continue
			}
			prefixIdx := ref.idx

			// Check if routes exist for this prefix
			found := false
			routeFound := false

			rs := r.shards[prefixIdx.shardIdx()]
			for route := range rs.iterateRoutesForPrefixIndex(prefixIdx) {
				routeFound = true // At least one route exists
				if rs.nextHops.Get(route.nextHop) != nextHop(lookup.nextHop) || rs.nlris.Get(route.nlri).rd != lookup.rd {
					continue
				}
				if rs.rtas.Get(route.attributes).asn != lookup.asn {
					continue
				}
				found = true
				break
			}

			if !routeFound {
				t.Errorf("no routes found for %s for %d",
					lookup.addr, lookup.peer)
				continue
			}

			if !found {
				t.Errorf("cannot find %s for peer %d; NH: %s, RD: %s, ASN: %d, comment: %s",
					lookup.addr, lookup.peer,
					lookup.nextHop, lookup.rd, lookup.asn, lookup.comment)
				t.Logf("> available routes in tree for %s:", lookup.addr)
				for route := range rs.iterateRoutesForPrefixIndex(prefixIdx) {
					t.Logf("  peer %d, NH: %s, RD: %s, ASN: %d",
						route.peer,
						netip.Addr(rs.nextHops.Get(route.nextHop)),
						rs.nlris.Get(route.nlri).rd, rs.rtas.Get(route.attributes).asn)
				}
				t.Logf("> route history for prefix %s:", lookup.addr)
				for _, olookup := range lookups {
					if lookup.addr != olookup.addr {
						continue
					}
					t.Logf("  peer: %d, NH: %s, RD: %s, ASN: %d, comment: %s",
						olookup.peer, olookup.nextHop, olookup.rd, olookup.asn, olookup.comment)
				}
				if run == 1 {
					if testing.Verbose() {
						t.Log("> complete history:")
						for _, olookup := range lookups {
							t.Logf("  prefix: %s, peer: %d, NH: %s, RD: %s, ASN: %d comment: %s",
								olookup.addr,
								olookup.peer, olookup.nextHop, olookup.rd, olookup.asn, olookup.comment)
						}
					} else {
						t.Log("> complete history available in verbose mode")
					}
				}
			}
		}
		if removed < 5 {
			t.Error("did not remove more than 5 prefixes, suspicious...")
		}

		// Remove everything
		for _, peer := range peers {
			r.FlushPeer(map[uint32]struct{}{peer: {}})
		}

		// Check for leak of interned values across all shards
		totalNlris := 0
		totalNextHops := 0
		totalRtas := 0
		for _, rs := range r.shards {
			totalNlris += rs.nlris.Len()
			totalNextHops += rs.nextHops.Len()
			totalRtas += rs.rtas.Len()
		}
		if totalNlris > 0 {
			t.Errorf("%d NLRIs have leaked", totalNlris)
		}
		if totalNextHops > 0 {
			t.Errorf("%d next hops have leaked", totalNextHops)
		}
		if totalRtas > 0 {
			t.Errorf("%d route attributes have leaked", totalRtas)
		}

		if t.Failed() {
			break
		}
	}
}

func BenchmarkRTAHash(b *testing.B) {
	rta := routeAttributes{
		asn:    2038,
		asPath: []uint32{1, 2, 3, 4, 5, 6, 7},
	}
	for b.Loop() {
		rta.Hash()
	}
}

func BenchmarkRTAEqual(b *testing.B) {
	makeRTA := func(asPathLen, communitiesLen, largeCommunitiesLen int) routeAttributes {
		rta := routeAttributes{
			asn:              65000,
			asPath:           make([]uint32, asPathLen),
			communities:      make([]uint32, communitiesLen),
			largeCommunities: make([]bgp.LargeCommunity, largeCommunitiesLen),
		}
		for i := range rta.asPath {
			rta.asPath[i] = uint32(64500 + i)
		}
		for i := range rta.communities {
			rta.communities[i] = uint32(65000<<16 + i)
		}
		for i := range rta.largeCommunities {
			rta.largeCommunities[i] = bgp.LargeCommunity{ASN: 65000, LocalData1: uint32(i), LocalData2: uint32(i)}
		}
		return rta
	}

	for _, size := range []struct {
		asPath, communities, largeCommunities int
	}{
		{2, 0, 0},
		{5, 8, 2},
		{10, 30, 5},
		{20, 100, 20},
	} {
		b.Run(fmt.Sprintf("%d-%d-%d", size.asPath, size.communities, size.largeCommunities), func(b *testing.B) {
			rta1 := makeRTA(size.asPath, size.communities, size.largeCommunities)
			rta2 := makeRTA(size.asPath, size.communities, size.largeCommunities)
			for b.Loop() {
				if !rta1.Equal(rta2) {
					b.Fatal("Equal() == false")
				}
			}
		})
	}
}

func TestRIBLookupNextHop(t *testing.T) {
	r := newRIB(1)
	prefix := netip.MustParsePrefix("2001:db8:1::/64")
	for i, nh := range []string{"2001:db8::a", "2001:db8::b", "2001:db8::c"} {
		r.AddRoute(prefix, rawRoute{
			peer:       uint32(i),
			nlri:       nlri{family: bgp.RF_IPv6_UC},
			nextHop:    nextHop(netip.MustParseAddr(nh)),
			attributes: routeAttributes{asn: uint32(100 + i)},
			prefixLen:  64,
		})
	}
	// This next hop is known, but not for the prefix we look up.
	r.AddRoute(netip.MustParsePrefix("2001:db8:2::/64"), rawRoute{
		peer:       1,
		nlri:       nlri{family: bgp.RF_IPv6_UC},
		nextHop:    nextHop(netip.MustParseAddr("2001:db8::d")),
		attributes: routeAttributes{asn: 200},
		prefixLen:  64,
	})

	for _, tc := range []struct {
		name     string
		nextHop  netip.Addr
		expected uint32
	}{
		{"no next hop", netip.Addr{}, 100},
		{"unspecified next hop", netip.IPv6Unspecified(), 100},
		{"first route", netip.MustParseAddr("2001:db8::a"), 100},
		{"middle route", netip.MustParseAddr("2001:db8::b"), 101},
		{"last route", netip.MustParseAddr("2001:db8::c"), 102},
		{"next hop of another prefix", netip.MustParseAddr("2001:db8::d"), 100},
		{"unknown next hop", netip.MustParseAddr("2001:db8::e"), 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attributes, _, _, found := r.LookupRoute(netip.MustParseAddr("2001:db8:1::1"), tc.nextHop)
			if !found {
				t.Fatal("LookupRoute() did not find a route")
			}
			if diff := helpers.Diff(attributes.asn, tc.expected); diff != "" {
				t.Errorf("LookupRoute() (-got, +want):\n%s", diff)
			}
		})
	}
}
