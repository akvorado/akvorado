// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"testing/synctest"
	"time"

	"akvorado/common/helpers"
	"akvorado/common/reporter"

	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
	"github.com/osrg/gobgp/v4/pkg/packet/bmp"
)

// waitContext is a canceled context. It records if something waited for it.
type waitContext struct {
	context.Context
	waited bool
}

func (ctx *waitContext) Done() <-chan struct{} {
	ctx.waited = true
	return ctx.Context.Done()
}

// runBubble runs a subtest with a fake clock.
func runBubble(t *testing.T, name string, fn func(t *testing.T)) {
	t.Run(name, func(t *testing.T) {
		synctest.Test(t, fn)
	})
}

func TestExporterRIBs(t *testing.T) {
	const (
		exporter1 = "::ffff:192.0.2.1"
		exporter2 = "192.0.2.2"
		unknown   = "::ffff:192.0.2.3"

		none    = 0
		waiting = 1
	)
	peer1 := peerKey{ip: netip.MustParseAddr("203.0.113.1")}
	peer2 := peerKey{ip: netip.MustParseAddr("203.0.113.2")}

	setup := func(t *testing.T, fallback bool) (*Provider, *reporter.Reporter) {
		t.Helper()
		r := reporter.NewMock(t)
		config := DefaultConfiguration().(Configuration)
		config.ExporterFallback = fallback
		p := NewMock(t, r, config)
		p.active.Store(true)
		return p, r
	}
	connect := func(p *Provider, exporter string) *connection {
		c := p.newConnection(nil, netip.MustParseAddr(exporter))
		p.registerConnection(c)
		p.attachConnection(c)
		return c
	}
	disconnect := func(p *Provider, c *connection) {
		p.detachConnection(c)
		close(c.done)
	}
	peerUp := func(t *testing.T, p *Provider, c *connection, pkey peerKey, families ...bgp.Family) {
		t.Helper()
		capabilities := []bgp.ParameterCapabilityInterface{}
		for _, family := range families {
			capabilities = append(capabilities, bgp.NewCapMultiProtocol(family))
		}
		open, err := bgp.NewBGPOpenMessage(65000, 30, netip.MustParseAddr("192.0.2.100"),
			[]bgp.OptionParameterInterface{bgp.NewOptionParameterCapability(capabilities)})
		if err != nil {
			t.Fatalf("NewBGPOpenMessage() error:\n%+v", err)
		}
		p.handlePeerUpNotification(c, pkey, &bmp.BMPPeerUpNotification{
			SentOpenMsg:     open,
			ReceivedOpenMsg: open,
		})
	}
	endOfRIB := func(p *Provider, c *connection, pkey peerKey, family bgp.Family) {
		p.handleRouteMonitoring(c, pkey, &bmp.BMPRouteMonitoring{BGPUpdate: bgp.NewEndOfRib(family)})
	}
	paths := func(t *testing.T, prefixes []string) []bgp.PathNLRI {
		t.Helper()
		result := []bgp.PathNLRI{}
		for _, prefix := range prefixes {
			nlri, err := bgp.NewIPAddrPrefix(netip.MustParsePrefix(prefix))
			if err != nil {
				t.Fatalf("NewIPAddrPrefix() error:\n%+v", err)
			}
			result = append(result, bgp.PathNLRI{NLRI: nlri})
		}
		return result
	}
	announce := func(t *testing.T, p *Provider, c *connection, pkey peerKey, asn uint32, prefixes ...string) {
		t.Helper()
		nh, err := bgp.NewPathAttributeNextHop(netip.MustParseAddr("198.51.100.1"))
		if err != nil {
			t.Fatalf("NewPathAttributeNextHop() error:\n%+v", err)
		}
		asPath := bgp.NewPathAttributeAsPath([]bgp.AsPathParamInterface{
			bgp.NewAs4PathParam(bgp.BGP_ASPATH_ATTR_TYPE_SEQ, []uint32{asn}),
		})
		p.handleRouteMonitoring(c, pkey, &bmp.BMPRouteMonitoring{
			BGPUpdate: bgp.NewBGPUpdateMessage(nil,
				[]bgp.PathAttributeInterface{nh, asPath}, paths(t, prefixes)),
		})
	}
	withdraw := func(t *testing.T, p *Provider, c *connection, pkey peerKey, prefixes ...string) {
		t.Helper()
		p.handleRouteMonitoring(c, pkey, &bmp.BMPRouteMonitoring{
			BGPUpdate: bgp.NewBGPUpdateMessage(paths(t, prefixes), nil, nil),
		})
	}
	ready := func(p *Provider, c *connection) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.markReady(c)
	}
	checkDelayElapsed := func(t *testing.T, r *reporter.Reporter, expected map[string]string) {
		t.Helper()
		got := r.GetMetrics("akvorado_outlet_routing_provider_bmp_", "initial_delay_elapsed")
		if diff := helpers.Diff(got, expected); diff != "" {
			t.Errorf("Metrics (-got, +want):\n%s", diff)
		}
	}
	// check looks up an IP address for several exporters.
	check := func(t *testing.T, p *Provider, ip string, expected map[string]uint32) {
		t.Helper()
		synctest.Wait()
		got := map[string]uint32{}
		for exporter := range expected {
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			ctx := &waitContext{Context: canceled}
			result, _ := p.Lookup(ctx,
				netip.MustParseAddr(ip), netip.Addr{}, netip.MustParseAddr(exporter))
			got[exporter] = result.ASN
			if ctx.waited {
				got[exporter] = waiting
			}
		}
		if diff := helpers.Diff(got, expected); diff != "" {
			t.Errorf("Lookup(%q) (-got, +want):\n%s", ip, diff)
		}
	}

	runBubble(t, "no connection", func(t *testing.T) {
		p, _ := setup(t, true)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: none})
	})

	runBubble(t, "each exporter uses its own routes", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		c2 := connect(p, exporter2)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8")
		announce(t, p, c2, peer1, 65002, "10.1.0.0/16", "172.16.0.0/12")
		ready(p, c1)
		ready(p, c2)

		// The more specific route of the second exporter is ignored for the first one.
		check(t, p, "::ffff:10.1.0.1", map[string]uint32{exporter1: 65001, exporter2: 65002, unknown: 65002})
		// No fallback when the exporter has routes, but none for this address.
		check(t, p, "::ffff:172.16.0.1", map[string]uint32{exporter1: none, exporter2: 65002, unknown: 65002})
	})

	runBubble(t, "wait for End-of-RIB", func(t *testing.T) {
		p, r := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1, bgp.RF_IPv4_UC, bgp.RF_IPv6_UC, bgp.RF_FS_IPv4_UC)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		endOfRIB(p, c, peer1, bgp.RF_IPv4_UC)
		time.Sleep(readyDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: waiting})

		// Another peer shows up just after the last End-of-RIB.
		endOfRIB(p, c, peer1, bgp.RF_IPv6_UC)
		time.Sleep(readyDelay / 2)
		peerUp(t, p, c, peer2)
		time.Sleep(readyDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: waiting})

		endOfRIB(p, c, peer2, bgp.RF_IPv4_UC)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: waiting})
		time.Sleep(readyDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, unknown: 65001})

		checkDelayElapsed(t, r, map[string]string{})

		// Later peers don't block.
		peerUp(t, p, c, peerKey{ip: netip.MustParseAddr("203.0.113.3")})
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, unknown: 65001})
	})

	runBubble(t, "peer down while waiting", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		peerUp(t, p, c, peer2)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		endOfRIB(p, c, peer1, bgp.RF_IPv4_UC)
		p.handlePeerDownNotification(c, peer2)
		time.Sleep(readyDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
	})

	runBubble(t, "no End-of-RIB", func(t *testing.T) {
		p, r := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		time.Sleep(p.config.InitialDelay - time.Second)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: waiting})
		time.Sleep(time.Second)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, unknown: 65001})
		checkDelayElapsed(t, r, map[string]string{
			`initial_delay_elapsed_total{exporter="192.0.2.1"}`: "1",
		})
	})

	runBubble(t, "End-of-RIB just before the end of the initial delay", func(t *testing.T) {
		p, r := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		time.Sleep(p.config.InitialDelay - time.Second)
		endOfRIB(p, c, peer1, bgp.RF_IPv4_UC)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting})
		time.Sleep(time.Second)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
		checkDelayElapsed(t, r, map[string]string{})
	})

	runBubble(t, "no peer", func(t *testing.T) {
		p, r := setup(t, true)
		connect(p, exporter1)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting})
		time.Sleep(p.config.InitialDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: none})
		checkDelayElapsed(t, r, map[string]string{})
	})

	runBubble(t, "new peer while the timer is firing", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		endOfRIB(p, c, peer1, bgp.RF_IPv4_UC)
		p.mu.Lock()
		time.Sleep(readyDelay)
		c.readyAt = c.deadline
		p.mu.Unlock()
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting})
	})

	runBubble(t, "blocked lookup is resumed", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		done := make(chan uint32)
		go func() {
			result, _ := p.Lookup(t.Context(),
				netip.MustParseAddr("::ffff:10.0.0.1"), netip.Addr{}, netip.MustParseAddr(exporter1))
			done <- result.ASN
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("Lookup() did not wait")
		default:
		}
		ready(p, c)
		select {
		case got := <-done:
			if diff := helpers.Diff(got, uint32(65001)); diff != "" {
				t.Fatalf("Lookup() (-got, +want):\n%s", diff)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Lookup() is still blocked")
		}
	})

	runBubble(t, "fallback waits on start only", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		c2 := connect(p, exporter2)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8")
		announce(t, p, c2, peer1, 65002, "10.0.0.0/8", "172.16.0.0/12")
		ready(p, c1)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, exporter2: waiting, unknown: waiting})
		ready(p, c2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, exporter2: 65002, unknown: 65002})

		// A new exporter uses the fallback until its routes are complete.
		c3 := connect(p, "192.0.2.4")
		announce(t, p, c3, peer1, 65003, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{"192.0.2.4": 65002, unknown: 65002})
		ready(p, c3)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{"192.0.2.4": 65003, unknown: 65002})
	})

	runBubble(t, "fallback waits for the initial delay at most", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		connect(p, exporter2)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		ready(p, c)
		time.Sleep(p.config.InitialDelay / 2)

		// Another exporter connects before the end of the initial delay.
		connect(p, "192.0.2.4")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{"192.0.2.4": waiting, unknown: waiting})
		time.Sleep(p.config.InitialDelay / 2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{"192.0.2.4": 65001, unknown: 65001})
	})

	runBubble(t, "fallback follows the number of prefixes", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		c2 := connect(p, exporter2)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8", "172.16.0.0/12")
		announce(t, p, c2, peer1, 65002, "10.0.0.0/8")
		// More routes, but not more prefixes
		announce(t, p, c2, peer2, 65002, "10.0.0.0/8")
		announce(t, p, c2, peerKey{ip: netip.MustParseAddr("203.0.113.3")}, 65002, "10.0.0.0/8")
		ready(p, c1)
		ready(p, c2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65001})

		// Same size, no change
		announce(t, p, c2, peer1, 65002, "10.1.0.0/16")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65001})
		announce(t, p, c2, peer1, 65002, "10.2.0.0/16")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65002})

		// The current fallback shrinks.
		withdraw(t, p, c2, peer1, "10.1.0.0/16", "10.2.0.0/16")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65001})
		withdraw(t, p, c1, peer1, "10.0.0.0/8", "172.16.0.0/12")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65002, unknown: 65002})
	})

	runBubble(t, "first routes of the fallback", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		ready(p, c)
		connect(p, exporter2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, exporter2: waiting, unknown: waiting})
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, exporter2: 65001, unknown: 65001})
	})

	runBubble(t, "fallback expires", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8")
		ready(p, c1)
		c2 := connect(p, exporter2)
		announce(t, p, c2, peer1, 65002, "10.0.0.0/8")
		ready(p, c2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65001})
		disconnect(p, c1)
		time.Sleep(p.config.Keep)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65002})
	})

	runBubble(t, "fallback loses a peer", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		c2 := connect(p, exporter2)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8", "172.16.0.0/12")
		announce(t, p, c2, peer1, 65002, "10.0.0.0/8")
		ready(p, c1)
		ready(p, c2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65001})
		p.handlePeerDownNotification(c1, peer1)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{unknown: 65002})
	})

	runBubble(t, "fallback disabled", func(t *testing.T) {
		p, _ := setup(t, false)
		c := connect(p, exporter1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: none})
		ready(p, c)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, unknown: none})
	})

	runBubble(t, "reconnection", func(t *testing.T) {
		p, r := setup(t, true)
		old := connect(p, exporter1)
		announce(t, p, old, peer1, 65001, "10.0.0.0/8", "172.16.0.0/12")
		ready(p, old)
		disconnect(p, old)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})

		// The old routes are used until the new ones are complete.
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65002, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
		endOfRIB(p, c, peer1, bgp.RF_IPv4_UC)
		time.Sleep(readyDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65002})
		check(t, p, "::ffff:172.16.0.1", map[string]uint32{exporter1: none})

		// The new routes don't expire.
		time.Sleep(2 * p.config.Keep)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65002})

		gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_",
			"peers", "routes", "prefixes_added", "prefixes_removed", "removed_peers")
		expectedMetrics := map[string]string{
			`peers{exporter="192.0.2.1"}`:                  "1",
			`routes{exporter="192.0.2.1"}`:                 "1",
			`prefixes_added_total{exporter="192.0.2.1"}`:   "3",
			`prefixes_removed_total{exporter="192.0.2.1"}`: "2",
			`removed_peers_total{exporter="192.0.2.1"}`:    "1",
		}
		if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
			t.Errorf("Metrics (-got, +want):\n%s", diff)
		}
	})

	runBubble(t, "reconnection with fallback disabled", func(t *testing.T) {
		p, _ := setup(t, false)
		old := connect(p, exporter1)
		announce(t, p, old, peer1, 65001, "10.0.0.0/8")
		ready(p, old)
		disconnect(p, old)
		c := connect(p, exporter1)
		announce(t, p, c, peer1, 65002, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
		time.Sleep(p.config.InitialDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65002})
	})

	runBubble(t, "connection replaced while replacing another one", func(t *testing.T) {
		p, _ := setup(t, true)
		connections := []*connection{}
		for range 3 {
			conn, remote := net.Pipe()
			t.Cleanup(func() {
				conn.Close()
				remote.Close()
			})
			connections = append(connections, p.newConnection(conn, netip.MustParseAddr(exporter1)))
		}
		wait := func(name string, ch <-chan struct{}) {
			t.Helper()
			select {
			case <-ch:
			case <-time.After(5 * time.Second):
				t.Fatalf("timeout while waiting for %s", name)
			}
		}
		register := func(c *connection) <-chan bool {
			result := make(chan bool, 1)
			go func() { result <- p.registerConnection(c) }()
			return result
		}
		checkRegistered := func(result <-chan bool, expected bool) {
			t.Helper()
			select {
			case got := <-result:
				if diff := helpers.Diff(got, expected); diff != "" {
					t.Errorf("registerConnection() (-got, +want):\n%s", diff)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("registerConnection() is still blocked")
			}
		}
		c1, c2, c3 := connections[0], connections[1], connections[2]
		checkRegistered(register(c1), true)
		p.attachConnection(c1)
		result2 := register(c2)
		wait("replacement of the first connection", c1.replaced)
		result3 := register(c3)
		wait("replacement of the second connection", c2.replaced)
		disconnect(p, c1)
		checkRegistered(result2, false)
		close(c2.done)
		checkRegistered(result3, true)
	})

	runBubble(t, "replaced connection stops processing messages", func(t *testing.T) {
		p, _ := setup(t, true)
		conn, remote := net.Pipe()
		defer remote.Close()
		c := p.newConnection(conn, netip.MustParseAddr(exporter1))
		ch := make(chan bmpMessage, 2)
		for range 2 {
			ch <- bmpMessage{msg: bmp.BMPMessage{
				Header: bmp.BMPHeader{Type: bmp.BMP_MSG_INITIATION},
				Body:   &bmp.BMPInitiation{},
			}}
		}
		close(ch)
		close(c.replaced)
		p.processMessages(c, ch)
		if diff := helpers.Diff(len(ch), 1); diff != "" {
			t.Errorf("Remaining messages (-got, +want):\n%s", diff)
		}
	})

	runBubble(t, "new connection down before being ready", func(t *testing.T) {
		p, r := setup(t, true)
		old := connect(p, exporter1)
		peerUp(t, p, old, peer1)
		announce(t, p, old, peer1, 65001, "10.0.0.0/8")
		ready(p, old)
		disconnect(p, old)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65002, "10.0.0.0/8", "172.16.0.0/12")
		disconnect(p, c)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})

		// Only the new routes are removed.
		gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_",
			"peers", "routes", "prefixes_added", "prefixes_removed", "removed_peers")
		expectedMetrics := map[string]string{
			`peers{exporter="192.0.2.1"}`:                  "1",
			`routes{exporter="192.0.2.1"}`:                 "1",
			`prefixes_added_total{exporter="192.0.2.1"}`:   "3",
			`prefixes_removed_total{exporter="192.0.2.1"}`: "2",
			`removed_peers_total{exporter="192.0.2.1"}`:    "1",
		}
		if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
			t.Errorf("Metrics (-got, +want):\n%s", diff)
		}
	})

	runBubble(t, "old routes expire while waiting for the new ones", func(t *testing.T) {
		p, _ := setup(t, true)
		old := connect(p, exporter1)
		announce(t, p, old, peer1, 65001, "10.0.0.0/8")
		ready(p, old)
		disconnect(p, old)
		time.Sleep(p.config.Keep - time.Second)
		c := connect(p, exporter1)
		announce(t, p, c, peer1, 65002, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
		time.Sleep(time.Second)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting})
		time.Sleep(p.config.InitialDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65002})
	})

	runBubble(t, "reconnections do not extend the delay", func(t *testing.T) {
		p, _ := setup(t, true)
		c := connect(p, exporter1)
		time.Sleep(p.config.InitialDelay / 2)
		disconnect(p, c)
		c = connect(p, exporter1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting})
		time.Sleep(p.config.InitialDelay / 2)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001})
	})

	runBubble(t, "connection down with incomplete routes", func(t *testing.T) {
		p, r := setup(t, true)
		c := connect(p, exporter1)
		peerUp(t, p, c, peer1)
		announce(t, p, c, peer1, 65001, "10.0.0.0/8")
		disconnect(p, c)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: waiting, unknown: waiting})
		time.Sleep(p.config.InitialDelay)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: none, unknown: none})
		checkDelayElapsed(t, r, map[string]string{})
	})

	runBubble(t, "no reconnection", func(t *testing.T) {
		p, _ := setup(t, true)
		c1 := connect(p, exporter1)
		c2 := connect(p, exporter2)
		announce(t, p, c1, peer1, 65001, "10.0.0.0/8")
		announce(t, p, c2, peer1, 65002, "10.0.0.0/8", "172.16.0.0/12")
		ready(p, c1)
		ready(p, c2)
		disconnect(p, c2)
		time.Sleep(p.config.Keep)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: 65001, exporter2: 65001, unknown: 65001})
		disconnect(p, c1)
		time.Sleep(p.config.Keep)
		check(t, p, "::ffff:10.0.0.1", map[string]uint32{exporter1: none, exporter2: none, unknown: none})
		if diff := helpers.Diff(len(p.ribs.Load().exporters), 0); diff != "" {
			t.Errorf("Number of RIBs (-got, +want):\n%s", diff)
		}
	})
}

func TestSimilarSizes(t *testing.T) {
	cases := []struct {
		A, B     int
		Expected bool
	}{
		{0, 0, true},
		{0, 1, false},
		{9, 10, false},
		{10, 11, true},
		{100, 110, true},
		{100, 111, false},
	}
	for _, tc := range cases {
		if diff := helpers.Diff(similarSizes(tc.A, tc.B), tc.Expected); diff != "" {
			t.Errorf("similarSizes(%d, %d) (-got, +want):\n%s", tc.A, tc.B, diff)
		}
		if diff := helpers.Diff(similarSizes(tc.B, tc.A), tc.Expected); diff != "" {
			t.Errorf("similarSizes(%d, %d) (-got, +want):\n%s", tc.B, tc.A, diff)
		}
	}
}
