// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"akvorado/common/daemon"
	"akvorado/common/helpers"
	"akvorado/common/reporter"

	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
	"github.com/osrg/gobgp/v4/pkg/packet/bmp"
)

// BenchmarkExporters uses several exporters sending the same prefixes.
func BenchmarkExporters(b *testing.B) {
	const routes = 100_000
	exporterAddr := func(e int) netip.Addr {
		return netip.AddrFrom4([4]byte{10, 0, byte(e >> 8), byte(e)})
	}
	peerFor := func(e, n int) peerKey {
		return peerKey{ip: netip.AddrFrom4([4]byte{10, byte(n + 1), byte(e >> 8), byte(e)})}
	}
	connect := func(p *Provider, e int) *connection {
		c := p.newConnection(nil, exporterAddr(e))
		p.registerConnection(c)
		p.attachConnection(c)
		return c
	}
	ready := func(p *Provider, c *connection) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.markReady(c)
	}
	messagesFor := func(e, n int, sameAttributes bool) []*bmp.BMPRouteMonitoring {
		seed := uint64(e*2 + n + 1)
		if sameAttributes {
			seed = 1
		}
		messages := make([]*bmp.BMPRouteMonitoring, 0, routes)
		for r := range randomRealWorldRoutes4(rand.New(rand.NewPCG(10, 10)), rand.New(rand.NewPCG(seed, seed)), routes) {
			prefix, err := bgp.NewIPAddrPrefix(r.Prefix)
			if err != nil {
				b.Fatalf("NewIPAddrPrefix() error:\n%+v", err)
			}
			nh, err := bgp.NewPathAttributeNextHop(peerFor(e, n).ip)
			if err != nil {
				b.Fatalf("NewPathAttributeNextHop() error:\n%+v", err)
			}
			attributes := []bgp.PathAttributeInterface{
				nh,
				bgp.NewPathAttributeAsPath([]bgp.AsPathParamInterface{
					bgp.NewAs4PathParam(bgp.BGP_ASPATH_ATTR_TYPE_SEQ, r.ASPath),
				}),
				// The generator output is not shared between exporters.
				bgp.NewPathAttributeCommunities(slices.Clone(r.Communities)),
			}
			messages = append(messages, &bmp.BMPRouteMonitoring{
				BGPUpdate: bgp.NewBGPUpdateMessage(nil, attributes, []bgp.PathNLRI{{NLRI: prefix}}),
			})
		}
		return messages
	}
	heap := func() uint64 {
		var stats runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&stats)
		return stats.HeapAlloc
	}

	ips := []netip.Addr{}
	for r := range randomRealWorldRoutes4(rand.New(rand.NewPCG(10, 10)), rand.New(rand.NewPCG(1, 1)), routes) {
		ips = append(ips, helpers.AddrTo6(r.Prefix.Addr()))
	}
	rand.New(rand.NewPCG(5, 5)).Shuffle(len(ips), func(i, j int) { ips[i], ips[j] = ips[j], ips[i] })

	for _, exporters := range []int{1, 5, 20} {
		for _, attributes := range []string{"same", "distinct"} {
			if exporters == 1 && attributes == "same" {
				continue
			}
			b.Run(fmt.Sprintf("%d exporters, %s attributes", exporters, attributes), func(b *testing.B) {
				same := attributes == "same"
				provider, err := DefaultConfiguration().New(reporter.NewMock(b), Dependencies{
					Daemon: daemon.NewMock(b),
				})
				if err != nil {
					b.Fatalf("New() error:\n%+v", err)
				}
				p := provider.(*Provider)
				p.state = stateStarted // no timer keeping the provider in memory

				// Insert the routes of all exporters at the same time.
				before := heap()
				messages := make([][]*bmp.BMPRouteMonitoring, exporters)
				var wg sync.WaitGroup
				for e := range exporters {
					wg.Go(func() { messages[e] = messagesFor(e, 0, same) })
				}
				wg.Wait()
				connections := make([]*connection, exporters)
				for e := range exporters {
					connections[e] = connect(p, e)
				}
				start := time.Now()
				for e := range exporters {
					wg.Go(func() {
						for _, m := range messages[e] {
							p.handleRouteMonitoring(connections[e], peerFor(e, 0), m)
						}
					})
				}
				wg.Wait()
				inserted := time.Since(start)
				clear(messages)
				after := heap()
				for _, c := range connections {
					ready(p, c)
				}
				total := float64(exporters * routes)

				b.Run("insertion", func(b *testing.B) {
					for b.Loop() {
					}
					b.ReportMetric(0, "ns/op")
					b.ReportMetric(float64(inserted.Nanoseconds())/total, "ns/route")
					b.ReportMetric(float64(after-before)/total, "B/route")
				})

				exporterAddrs := make([]netip.Addr, exporters)
				nextHops := make([]netip.Addr, exporters)
				for e := range exporters {
					exporterAddrs[e] = helpers.AddrTo6(exporterAddr(e))
					nextHops[e] = helpers.AddrTo6(peerFor(e, 0).ip)
				}
				unknown := helpers.AddrTo6(exporterAddr(1000))
				b.Run("lookup source", func(b *testing.B) {
					i := 0
					for b.Loop() {
						p.Lookup(b.Context(), ips[i%routes], netip.Addr{}, exporterAddrs[i%exporters])
						i++
					}
				})
				b.Run("lookup destination", func(b *testing.B) {
					i := 0
					for b.Loop() {
						p.Lookup(b.Context(), ips[i%routes], nextHops[i%exporters], exporterAddrs[i%exporters])
						i++
					}
				})
				b.Run("lookup unknown exporter", func(b *testing.B) {
					i := 0
					for b.Loop() {
						p.Lookup(b.Context(), ips[i%routes], netip.Addr{}, unknown)
						i++
					}
				})
				b.Run("lookup parallel", func(b *testing.B) {
					var worker atomic.Int64
					b.RunParallel(func(pb *testing.PB) {
						i := int(worker.Add(1)) * 7919
						for pb.Next() {
							p.Lookup(b.Context(), ips[i%routes], nextHops[i%exporters], exporterAddrs[i%exporters])
							i++
						}
					})
				})

				// The timer is not stopped while adding the routes back,
				// otherwise there would be too many iterations.
				measure := func(b *testing.B, setup, fn func()) {
					b.Helper()
					var elapsed time.Duration
					count := 0
					for b.Loop() {
						setup()
						start := time.Now()
						fn()
						elapsed += time.Since(start)
						count++
					}
					b.ReportMetric(0, "ns/op")
					b.ReportMetric(float64(elapsed.Nanoseconds())/float64(count)/1_000_000, "ms/flush")
				}
				b.Run("peer down", func(b *testing.B) {
					c := connections[0]
					pkey := peerFor(0, 1)
					messages := messagesFor(0, 1, same)
					measure(b, func() {
						for _, m := range messages {
							p.handleRouteMonitoring(c, pkey, m)
						}
					}, func() {
						p.handlePeerDownNotification(c, pkey)
					})
				})
				b.Run("exporter down, 5 peers", func(b *testing.B) {
					var c *connection
					messages := messagesFor(exporters, 0, same)
					measure(b, func() {
						c = connect(p, exporters)
						for n := range 5 {
							for _, m := range messages {
								p.handleRouteMonitoring(c, peerFor(exporters, n), m)
							}
						}
						ready(p, c)
					}, func() {
						p.detachConnection(c)
						p.mu.Lock()
						defer p.mu.Unlock()
						p.expireConnection(c)
					})
				})
			})
		}
	}
}
