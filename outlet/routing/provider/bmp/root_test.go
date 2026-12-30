// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path"
	"slices"
	"strconv"
	"testing"
	"time"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/routing/provider"

	"github.com/osrg/gobgp/v4/pkg/packet/bgp"
	"github.com/osrg/gobgp/v4/pkg/packet/bmp"
)

// pipeConn is a side of a pipe with the same error as a TCP connection when
// reading after Close().
type pipeConn struct {
	net.Conn
}

func (c pipeConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if errors.Is(err, io.ErrClosedPipe) {
		err = net.ErrClosed
	}
	return n, err
}

func TestBMP(t *testing.T) {
	dial := func(t *testing.T, c *Provider) net.Conn {
		t.Helper()
		conn, err := net.Dial("tcp", c.LocalAddr().String())
		if err != nil {
			t.Fatalf("Dial() error:\n%+v", err)
		}
		t.Cleanup(func() {
			conn.Close()
		})
		return conn
	}
	// In a synctest bubble, time does not advance with real sockets.
	startWithoutListener := func(t *testing.T, p *Provider) {
		t.Helper()
		p.t.Go(func() error {
			<-p.t.Dying()
			return nil
		})
		t.Cleanup(func() {
			if err := p.Stop(); err != nil {
				t.Errorf("Stop() error:\n%+v", err)
			}
		})
	}
	dialPipe := func(t *testing.T, p *Provider) net.Conn {
		t.Helper()
		server, client := net.Pipe()
		c := p.newConnection(pipeConn{server}, netip.MustParseAddr("127.0.0.1"))
		p.t.Go(func() error {
			return p.serveConnection(c)
		})
		t.Cleanup(func() {
			client.Close()
		})
		return client
	}
	send := func(t *testing.T, conn net.Conn, pcap string) {
		t.Helper()
		_, err := conn.Write(helpers.ReadPcapL4(t, path.Join("testdata", pcap)))
		if err != nil {
			t.Fatalf("Write() error:\n%+v", err)
		}
	}
	// waitForMetrics polls the metrics until they match the expected ones.
	// Messages are processed by another goroutine, so we don't know when
	// this happens.
	waitForMetrics := func(t *testing.T, r *reporter.Reporter, expected map[string]string, filters ...string) {
		t.Helper()
		var diff string
		matches := 0
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			diff = helpers.Diff(r.GetMetrics("akvorado_outlet_routing_provider_bmp_", filters...), expected)
			if diff != "" {
				matches = 0
				continue
			}
			matches++
			if matches == 2 {
				/* We require two matches in a row. */
				return
			}
		}
		if diff != "" {
			t.Errorf("Metrics (-got, +want):\n%s", diff)
		}
	}
	dumpRIB := func(t *testing.T, c *Provider) map[netip.Addr][]string {
		t.Helper()
		result := map[netip.Addr][]string{}
		for _, conn := range c.ribs.Load().exporters {
			r := conn.rib
			for prefix, ref := range r.tree.Load().All() {
				prefixIdx := ref.idx
				rs := r.shards[prefixIdx.shardIdx()]
				rs.mu.RLock()
				for route := range rs.iterateRoutesForPrefixIndex(prefixIdx) {
					nlriRef := rs.nlris.Get(route.nlri)
					nh := rs.nextHops.Get(route.nextHop)
					attrs := rs.rtas.Get(route.attributes)
					var peer netip.Addr
					for pkey, pinfo := range conn.peers {
						if pinfo.reference == route.peer {
							peer = pkey.ip
							break
						}
					}
					if _, ok := result[peer.Unmap()]; !ok {
						result[peer.Unmap()] = []string{}
					}
					prefix = helpers.UnmapPrefix(prefix)
					peer = peer.Unmap()
					result[peer] = append(result[peer],
						fmt.Sprintf("[%s] %s via %s %s/%d %d %v %v %v",
							nlriRef.family,
							prefix, netip.Addr(nh).Unmap(),
							nlriRef.rd,
							nlriRef.path,
							attrs.asn, attrs.asPath,
							attrs.communities, attrs.largeCommunities))
					slices.Sort(result[peer])
				}
				rs.mu.RUnlock()
			}
		}
		return result
	}

	// The pcap files are extracted from BMP session from a Juniper vMX. See:
	// https://github.com/vincentbernat/network-lab/tree/master/lab-juniper-vmx-bmp

	runBubble(t, "init, terminate", func(t *testing.T) {
		r := reporter.NewMock(t)
		p := NewMock(t, r, DefaultConfiguration())
		startWithoutListener(t, p)
		conn := dialPipe(t, p)

		// Init+EOR
		send(t, conn, "bmp-init.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "0",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "0",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "0",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "0",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "0",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-buffer_size", "-message_queue")

		send(t, conn, "bmp-terminate.pcap")
		expectedMetrics = map[string]string{
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "0",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "0",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "0",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "1",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "0",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "0",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
		for i := 0; ; i++ {
			if _, err := conn.Write([]byte{1}); err != nil {
				break
			} else if i >= 200 {
				t.Fatal("Write() did not error while connection should be closed")
			}
			time.Sleep(5 * time.Millisecond)
		}

		time.Sleep(2 * time.Hour)
		expectedMetrics = map[string]string{
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "0",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "0",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "0",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "1",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "0",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "0",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	for _, length := range []uint32{0, 5, maxBMPMessageSize + 1, 0xffffffff} {
		t.Run(fmt.Sprintf("invalid length %d", length), func(t *testing.T) {
			r := reporter.NewMock(t)
			p := NewMock(t, r, DefaultConfiguration())
			helpers.StartStop(t, p)
			conn := dial(t, p)

			header := []byte{3, 0, 0, 0, 0, bmp.BMP_MSG_INITIATION}
			binary.BigEndian.PutUint32(header[1:5], length)
			if _, err := conn.Write(header); err != nil {
				t.Fatalf("Write() error:\n%+v", err)
			}

			// The server should close the connection.
			conn.SetReadDeadline(time.Now().Add(time.Second))
			_, err := conn.Read(make([]byte, 1))
			if err == nil {
				t.Fatal("Read() did not error while connection should be closed")
			} else if errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("Read() error:\n%+v", err)
			}

			gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_", "errors_total")
			expectedMetrics := map[string]string{
				`errors_total{error="invalid BMP message length",exporter="127.0.0.1"}`: "1",
			}
			if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
				t.Errorf("Metrics (-got, +want):\n%s", diff)
			}
		})
	}

	t.Run("init, peers up, eor", func(t *testing.T) {
		r := reporter.NewMock(t)
		p := NewMock(t, r, DefaultConfiguration())
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "8",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "0",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	t.Run("init, peers up, eor, reach NLRI", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-reach-addpath.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "26",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "18",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "11",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::3"): {
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/0 174 [65013 65013 174 174 174] [4260691978 4260691988] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/0 12322 [65013 65013 1299 1299 1299 12322] [4260691998] []",
				"[ipv6-unicast] 2001:db8::2/127 via 2001:db8::3 0:0/0 65013 [65013] [] []",
			},
			netip.MustParseAddr("2001:db8::7"): {
				"[ipv4-unicast] 192.0.2.6/31 via 192.0.2.7 0:0/0 65017 [65017] [] []",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::7 0:0/0 174 [65017 65013 174 174 174] [4260954122 4260954132] [{65017 300 4}]",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::7 0:0/0 12322 [65017 65017 1299 1299 1299 12322] [4260954142] [{65017 400 2}]",
				"[ipv6-unicast] 2001:db8::6/127 via 2001:db8::7 0:0/0 65017 [65017] [] []",
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [65017 65017 3356 64476] [4260955215] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:101/0 64476 [65017 65017 174 1299 64476] [4260954122 4260954132] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:102/0 64476 [65017 65017 174 3356 3356 3356 64476] [4260954122 4260954132] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/26 via 192.0.2.7 65017:103/0 64476 [65017 65017 3356 64476] [4260955215] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:101/0 396919 [65017 65017 174 29447 396919] [4260954124] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:102/0 396919 [65017 65017 6453 396919] [4260954131] []",
				"[l3vpn-ipv6-unicast] 2001:db8:4::/64 via 2001:db8::7 65017:101/0 29447 [65017 65017 1299 1299 1299 29447] [4260954412] []",
			},
			netip.MustParseAddr("192.0.2.1"): {
				"[ipv4-unicast] 192.0.2.0/31 via 192.0.2.1 0:0/0 65011 [65011] [] []",
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.1 0:0/0 64476 [65011 65011 174 1299 64476] [4260560906 4260560916] []",
				"[ipv4-unicast] 198.51.100.128/25 via 192.0.2.1 0:0/0 396919 [65011 65011 174 29447 396919] [4260560908] []",
			},
			netip.MustParseAddr("192.0.2.5"): {
				"[ipv4-unicast] 192.0.2.4/31 via 192.0.2.5 0:0/1 65500 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, no peers up, eor, reach NLRI", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			// Same metrics as previously, except the AddPath peer.
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "0",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "17",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "0",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "3",
			`routes{exporter="127.0.0.1"}`:                                                "17",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	t.Run("init, no peers up, eor, reach NLRI, peers up", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		c := NewMock(t, r, config)
		helpers.StartStop(t, c)
		conn := dial(t, c)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "25",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "17",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	t.Run("init, peers up, eor, reach NLRI, 1 peer down", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-peer-down.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "25",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "5",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "3",
			`routes{exporter="127.0.0.1"}`:                                                "14",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "1",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::3"): {
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/0 174 [65013 65013 174 174 174] [4260691978 4260691988] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/0 12322 [65013 65013 1299 1299 1299 12322] [4260691998] []",
				"[ipv6-unicast] 2001:db8::2/127 via 2001:db8::3 0:0/0 65013 [65013] [] []",
			},
			netip.MustParseAddr("2001:db8::7"): {
				"[ipv4-unicast] 192.0.2.6/31 via 192.0.2.7 0:0/0 65017 [65017] [] []",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::7 0:0/0 174 [65017 65013 174 174 174] [4260954122 4260954132] [{65017 300 4}]",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::7 0:0/0 12322 [65017 65017 1299 1299 1299 12322] [4260954142] [{65017 400 2}]",
				"[ipv6-unicast] 2001:db8::6/127 via 2001:db8::7 0:0/0 65017 [65017] [] []",
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [65017 65017 3356 64476] [4260955215] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:101/0 64476 [65017 65017 174 1299 64476] [4260954122 4260954132] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:102/0 64476 [65017 65017 174 3356 3356 3356 64476] [4260954122 4260954132] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/26 via 192.0.2.7 65017:103/0 64476 [65017 65017 3356 64476] [4260955215] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:101/0 396919 [65017 65017 174 29447 396919] [4260954124] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:102/0 396919 [65017 65017 6453 396919] [4260954131] []",
				"[l3vpn-ipv6-unicast] 2001:db8:4::/64 via 2001:db8::7 65017:101/0 29447 [65017 65017 1299 1299 1299 29447] [4260954412] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("only accept RD 65017:104", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("65017:104")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "25",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "1",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "1",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::7"): {
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [65017 65017 3356 64476] [4260955215] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("only accept RD 0:0", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("0:0")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "25",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "10",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "8",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "2",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::3"): {
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/0 174 [65013 65013 174 174 174] [4260691978 4260691988] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/0 12322 [65013 65013 1299 1299 1299 12322] [4260691998] []",
				"[ipv6-unicast] 2001:db8::2/127 via 2001:db8::3 0:0/0 65013 [65013] [] []",
			},
			netip.MustParseAddr("2001:db8::7"): {
				"[ipv4-unicast] 192.0.2.6/31 via 192.0.2.7 0:0/0 65017 [65017] [] []",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::7 0:0/0 174 [65017 65013 174 174 174] [4260954122 4260954132] [{65017 300 4}]",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::7 0:0/0 12322 [65017 65017 1299 1299 1299 12322] [4260954142] [{65017 400 2}]",
				"[ipv6-unicast] 2001:db8::6/127 via 2001:db8::7 0:0/0 65017 [65017] [] []",
			},
			netip.MustParseAddr("192.0.2.1"): {
				"[ipv4-unicast] 192.0.2.0/31 via 192.0.2.1 0:0/0 65011 [65011] [] []",
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.1 0:0/0 64476 [65011 65011 174 1299 64476] [4260560906 4260560916] []",
				"[ipv4-unicast] 198.51.100.128/25 via 192.0.2.1 0:0/0 396919 [65011 65011 174 29447 396919] [4260560908] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("only accept RT 65017:101", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RTs = []RT{MustParseRT("65017:101")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`:                 "3",
			`prefixes_added_total{exporter="127.0.0.1"}`:   "3",
			`prefixes_removed_total{exporter="127.0.0.1"}`: "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`: "0",
		}
		waitForMetrics(t, r, expectedMetrics, "routes", "prefixes_")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::7"): {
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:101/0 64476 [65017 65017 174 1299 64476] [4260954122 4260954132] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:101/0 396919 [65017 65017 174 29447 396919] [4260954124] []",
				"[l3vpn-ipv6-unicast] 2001:db8:4::/64 via 2001:db8::7 65017:101/0 29447 [65017 65017 1299 1299 1299 29447] [4260954412] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("only accept RT 65017:103", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RTs = []RT{MustParseRT("65017:103")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`:                 "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:   "1",
			`prefixes_removed_total{exporter="127.0.0.1"}`: "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`: "1",
		}
		waitForMetrics(t, r, expectedMetrics, "routes", "prefixes_")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::7"): {
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [65017 65017 3356 64476] [4260955215] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/26 via 192.0.2.7 65017:103/0 64476 [65017 65017 3356 64476] [4260955215] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("reject all with non-matching RT", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RTs = []RT{MustParseRT("1:1")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`: "0",
		}
		waitForMetrics(t, r, expectedMetrics, "routes")
	})

	t.Run("accept RD 65017:104 and RT 65017:103", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("65017:104")}
		configP.RTs = []RT{MustParseRT("65017:103")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`:                 "1",
			`prefixes_added_total{exporter="127.0.0.1"}`:   "1",
			`prefixes_removed_total{exporter="127.0.0.1"}`: "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`: "0",
		}
		waitForMetrics(t, r, expectedMetrics, "routes", "prefixes_")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::7"): {
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [65017 65017 3356 64476] [4260955215] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("only accept RT 0", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RTs = []RT{MustParseRT("0")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`:                 "10",
			`prefixes_added_total{exporter="127.0.0.1"}`:   "8",
			`prefixes_removed_total{exporter="127.0.0.1"}`: "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`: "2",
		}
		waitForMetrics(t, r, expectedMetrics, "routes", "prefixes_")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::3"): {
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/0 174 [65013 65013 174 174 174] [4260691978 4260691988] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/0 12322 [65013 65013 1299 1299 1299 12322] [4260691998] []",
				"[ipv6-unicast] 2001:db8::2/127 via 2001:db8::3 0:0/0 65013 [65013] [] []",
			},
			netip.MustParseAddr("2001:db8::7"): {
				"[ipv4-unicast] 192.0.2.6/31 via 192.0.2.7 0:0/0 65017 [65017] [] []",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::7 0:0/0 174 [65017 65013 174 174 174] [4260954122 4260954132] [{65017 300 4}]",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::7 0:0/0 12322 [65017 65017 1299 1299 1299 12322] [4260954142] [{65017 400 2}]",
				"[ipv6-unicast] 2001:db8::6/127 via 2001:db8::7 0:0/0 65017 [65017] [] []",
			},
			netip.MustParseAddr("192.0.2.1"): {
				"[ipv4-unicast] 192.0.2.0/31 via 192.0.2.1 0:0/0 65011 [65011] [] []",
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.1 0:0/0 64476 [65011 65011 174 1299 64476] [4260560906 4260560916] []",
				"[ipv4-unicast] 198.51.100.128/25 via 192.0.2.1 0:0/0 396919 [65011 65011 174 29447 396919] [4260560908] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, peers up, eor, reach, unreach", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("0:0")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-unreach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "33",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "8",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "8",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "2",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, l3vpn peer", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "3",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "1",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "2",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [65019] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [65019 65019 64476] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, loc-rib peer", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-locrib.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "5",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "0",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "5",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "4",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		// LOC RIB always use ADD-PATH. The pcap is from GoBGP using these paths
		// inserted into the global RIB (v4Path is a small helper that also adds
		// a constant set of communities):
		//
		// return []*apiutil.Path{
		// 	v4Path("198.51.100.0/25", "192.0.2.1", "192.0.2.1", 65011,
		// 		[]uint32{65011, 174, 64476}),
		// 	v4Path("198.51.100.0/25", "192.0.2.5", "192.0.2.5", 65015,
		// 		[]uint32{65015, 3356, 64476}),
		// 	v4Path("198.51.100.128/25", "192.0.2.1", "192.0.2.1", 65011,
		// 		[]uint32{65011, 174, 29447, 396919}),
		// 	v6Path("2001:db8:1::/64", "2001:db8::3", "2001:db8::3", 65013,
		// 		[]uint32{65013, 174, 174, 174}),
		// 	v6Path("2001:db8:2::/64", "2001:db8::3", "2001:db8::3", 65013,
		// 		[]uint32{65013, 1299, 12322}),
		// }

		expectedRIB := map[netip.Addr][]string{
			{}: {
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.1 0:0/1 64476 [65011 174 64476] [4245356545 4245356546] [{65000 300 4}]",
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.5 0:0/2 64476 [65015 3356 64476] [4245356545 4245356546] [{65000 300 4}]",
				"[ipv4-unicast] 198.51.100.128/25 via 192.0.2.1 0:0/1 396919 [65011 174 29447 396919] [4245356545 4245356546] [{65000 300 4}]",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/1 174 [65013 174 174 174] [4245356545 4245356546] [{65000 300 4}]",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/1 12322 [65013 1299 12322] [4245356545 4245356546] [{65000 300 4}]",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, l3vpn peer, filtering on 65500:108", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("65500:108")}
		c := NewMock(t, r, configP)
		helpers.StartStop(t, c)
		conn := dial(t, c)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`: "2",
		}
		waitForMetrics(t, r, expectedMetrics, "routes")
	})

	t.Run("init, l3vpn peer, filtering on 65500:110", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.RDs = []RD{MustParseRD("65500:110")}
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`: "0",
		}
		waitForMetrics(t, r, expectedMetrics, "routes")
	})

	t.Run("init, l3vpn peer, do not collect AS paths or communities", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectCommunities = false
		configP.CollectASPaths = false
		c := NewMock(t, r, configP)
		helpers.StartStop(t, c)
		conn := dial(t, c)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`: "2",
		}
		waitForMetrics(t, r, expectedMetrics, "routes")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, c)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, l3vpn peer, do not collect ASNs", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectASNs = false
		configP.CollectCommunities = false
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`routes{exporter="127.0.0.1"}`: "2",
		}
		waitForMetrics(t, r, expectedMetrics, "routes")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 0 [65019] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 0 [65019 65019 64476] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, peers up, eor, unreach", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-unreach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "16",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "0",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	t.Run("init, peers up, eor, reach, unreach×2", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectASNs = false
		configP.CollectASPaths = false
		configP.CollectCommunities = false
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-unreach.pcap")
		send(t, conn, "bmp-unreach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "41",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "1",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "9",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::7"): {
				// This route stays because we tweaked it in reach.pcap
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 0 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, peers up, eor, reach×2, unreach", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-eor.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-unreach.pcap")
		send(t, conn, "bmp-unreach.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "41",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "1",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "9",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	t.Run("init, peers up, reach, eor", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectASPaths = false
		configP.CollectCommunities = false
		p := NewMock(t, r, configP)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-eor.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "4",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "25",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "4",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "4",
			`routes{exporter="127.0.0.1"}`:                                                "17",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "7",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("2001:db8::3"): {
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::3 0:0/0 174 [] [] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::3 0:0/0 12322 [] [] []",
				"[ipv6-unicast] 2001:db8::2/127 via 2001:db8::3 0:0/0 65013 [] [] []",
			},
			netip.MustParseAddr("2001:db8::7"): {
				"[ipv4-unicast] 192.0.2.6/31 via 192.0.2.7 0:0/0 65017 [] [] []",
				"[ipv6-unicast] 2001:db8:1::/64 via 2001:db8::7 0:0/0 174 [] [] []",
				"[ipv6-unicast] 2001:db8:2::/64 via 2001:db8::7 0:0/0 12322 [] [] []",
				"[ipv6-unicast] 2001:db8::6/127 via 2001:db8::7 0:0/0 65017 [] [] []",
				"[l2vpn-evpn] 198.51.100.0/26 via 2001:db8::7 65017:104/0 64476 [] [] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:101/0 64476 [] [] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/25 via 192.0.2.7 65017:102/0 64476 [] [] []",
				"[l3vpn-ipv4-unicast] 198.51.100.0/26 via 192.0.2.7 65017:103/0 64476 [] [] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:101/0 396919 [] [] []",
				"[l3vpn-ipv4-unicast] 198.51.100.128/25 via 192.0.2.7 65017:102/0 396919 [] [] []",
				"[l3vpn-ipv6-unicast] 2001:db8:4::/64 via 2001:db8::7 65017:101/0 29447 [] [] []",
			},
			netip.MustParseAddr("192.0.2.1"): {
				"[ipv4-unicast] 192.0.2.0/31 via 192.0.2.1 0:0/0 65011 [] [] []",
				"[ipv4-unicast] 198.51.100.0/25 via 192.0.2.1 0:0/0 64476 [] [] []",
				"[ipv4-unicast] 198.51.100.128/25 via 192.0.2.1 0:0/0 396919 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	runBubble(t, "init, l3vpn peer, connection down", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectASPaths = false
		configP.CollectCommunities = false
		p := NewMock(t, r, configP)
		startWithoutListener(t, p)
		conn := dialPipe(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		conn.Close()
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "3",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "1",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "2",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}

		time.Sleep(2 * time.Hour)
		expectedMetrics = map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "3",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "1",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "0",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "2",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "2",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB = map[netip.Addr][]string{}
		gotRIB = dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, l3vpn peer, unknown family, reach", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		send(t, conn, "bmp-reach-unknown-family.pcap")
		ignoredMetric := `ignored_updates_total{error="afi-safi",exporter="127.0.0.1"}`
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "4",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "1",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "2",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			ignoredMetric: "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [65019] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [65019 65019 64476] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	t.Run("init, l3vpn peer, unhandled family, reach", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-l3vpn.pcap")
		send(t, conn, "bmp-reach-vpls.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "1",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "1",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "4",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "1",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`:                "1",
			`peers{exporter="127.0.0.1"}`:                                                 "2",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "2",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			`ignored_nlri_total{exporter="127.0.0.1",type="l2vpn-vpls"}`:                  "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
	})

	runBubble(t, "init, l3vpn peer, replaced by another connection, terminate", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		configP := config.(Configuration)
		configP.CollectASPaths = false
		configP.CollectCommunities = false
		p := NewMock(t, r, configP)
		startWithoutListener(t, p)

		conn1 := dialPipe(t, p)
		send(t, conn1, "bmp-init.pcap")
		send(t, conn1, "bmp-l3vpn.pcap")
		waitForMetrics(t, r, map[string]string{
			`routes{exporter="127.0.0.1"}`:                                           "2",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`: "1",
		}, "routes", "received_messages_total{exporter=\"127.0.0.1\",type=\"statistics-report\"}")
		conn2 := dialPipe(t, p)
		send(t, conn2, "bmp-init.pcap")
		send(t, conn2, "bmp-l3vpn.pcap")
		expectedMetrics := map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "2",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "2",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "6",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "2",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "2",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "4",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "2",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB := map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [] [] []",
			},
		}
		gotRIB := dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}

		time.Sleep(2 * time.Hour)
		expectedMetrics = map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "2",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "2",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "6",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "2",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "0",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "2",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "1",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "4",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "2",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")

		expectedRIB = map[netip.Addr][]string{
			netip.MustParseAddr("192.0.2.9"): {
				"[ipv4-unicast] 192.0.2.8/31 via 192.0.2.9 65500:108/0 65019 [] [] []",
				"[ipv4-unicast] 198.51.100.0/29 via 192.0.2.9 65500:108/0 64476 [] [] []",
			},
		}
		gotRIB = dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}

		send(t, conn2, "bmp-terminate.pcap")
		expectedMetrics = map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "2",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "2",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "6",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "2",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "1",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "2",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "2",
			`peers{exporter="127.0.0.1"}`:                                                 "1",
			`routes{exporter="127.0.0.1"}`:                                                "2",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "4",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "2",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "1",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
		gotRIB = dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}

		time.Sleep(2 * time.Hour)
		expectedMetrics = map[string]string{
			`received_messages_total{exporter="127.0.0.1",type="initiation"}`:             "2",
			`received_messages_total{exporter="127.0.0.1",type="peer-down-notification"}`: "0",
			`received_messages_total{exporter="127.0.0.1",type="peer-up-notification"}`:   "2",
			`received_messages_total{exporter="127.0.0.1",type="route-mirroring"}`:        "0",
			`received_messages_total{exporter="127.0.0.1",type="route-monitoring"}`:       "6",
			`received_messages_total{exporter="127.0.0.1",type="statistics-report"}`:      "2",
			`received_messages_total{exporter="127.0.0.1",type="termination"}`:            "1",
			`received_messages_total{exporter="127.0.0.1",type="unknown"}`:                "0",
			`opened_connections_total{exporter="127.0.0.1"}`:                              "2",
			`closed_connections_total{exporter="127.0.0.1"}`:                              "2",
			`peers{exporter="127.0.0.1"}`:                                                 "0",
			`routes{exporter="127.0.0.1"}`:                                                "0",
			`prefixes_added_total{exporter="127.0.0.1"}`:                                  "4",
			`prefixes_removed_total{exporter="127.0.0.1"}`:                                "4",
			`prefixes_updated_total{exporter="127.0.0.1"}`:                                "0",
			`removed_peers_total{exporter="127.0.0.1"}`:                                   "2",
		}
		waitForMetrics(t, r, expectedMetrics, "-locked_duration", "-buffer_size", "-message_queue")
		expectedRIB = map[netip.Addr][]string{}
		gotRIB = dumpRIB(t, p)
		if diff := helpers.Diff(gotRIB, expectedRIB); diff != "" {
			t.Errorf("RIB (-got, +want):\n%s", diff)
		}
	})

	runBubble(t, "reconnection", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration().(Configuration)
		p := NewMock(t, r, config)
		startWithoutListener(t, p)
		connect := func() net.Conn {
			t.Helper()
			conn := dialPipe(t, p)
			send(t, conn, "bmp-init.pcap")
			send(t, conn, "bmp-peers-up.pcap")
			send(t, conn, "bmp-eor.pcap")
			send(t, conn, "bmp-reach.pcap")
			return conn
		}
		check := func(closed, peers, routes string) {
			t.Helper()
			waitForMetrics(t, r, map[string]string{
				`closed_connections_total{exporter="127.0.0.1"}`: closed,
				`peers{exporter="127.0.0.1"}`:                    peers,
				`routes{exporter="127.0.0.1"}`:                   routes,
			}, "closed_connections_total", "peers", "routes")
		}

		// Connect to BMP. We get 4 peers and 17 routes.
		conn := connect()
		check("0", "4", "17")

		// Close the connection. The peers stay.
		conn.Close()
		check("1", "4", "17")

		// Move the clock forward a bit. The peers stay.
		time.Sleep(config.Keep / 2)
		check("1", "4", "17")

		// Reconnect, we have 4 new peers.
		connect()
		check("1", "8", "34")

		// Once the new routes are ready, the 4 old peers are removed.
		time.Sleep(readyDelay)
		check("1", "4", "17")

		// The new peers stay.
		time.Sleep(config.Keep)
		check("1", "4", "17")
	})

	t.Run("ignore connections without initiation", func(t *testing.T) {
		r := reporter.NewMock(t)
		p := NewMock(t, r, DefaultConfiguration())
		helpers.StartStop(t, p)
		waitForConnections := func(opened, closed string) {
			t.Helper()
			waitForMetrics(t, r, map[string]string{
				`opened_connections_total{exporter="127.0.0.1"}`: opened,
				`closed_connections_total{exporter="127.0.0.1"}`: closed,
			}, "opened_connections_total", "closed_connections_total")
		}
		checkLookup := func(expected bool) {
			t.Helper()
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			ctx := &waitContext{Context: canceled}
			p.Lookup(ctx, netip.MustParseAddr("2001:db8:1::10"), netip.Addr{}, netip.MustParseAddr("192.0.2.77"))
			if diff := helpers.Diff(ctx.waited, expected); diff != "" {
				t.Errorf("Lookup() waited (-got, +want):\n%s", diff)
			}
		}

		// Lookups are not blocked while the connection is up or after.
		conn := dial(t, p)
		if _, err := conn.Write([]byte{3, 0, 0, 0, 16, bmp.BMP_MSG_INITIATION}); err != nil {
			t.Fatalf("Write() error:\n%+v", err)
		}
		waitForConnections("1", "0")
		checkLookup(false)
		conn.Close()
		waitForConnections("1", "1")
		checkLookup(false)

		// A working connection is not closed.
		conn = dial(t, p)
		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		waitForMetrics(t, r, map[string]string{`peers{exporter="127.0.0.1"}`: "4"}, "peers")
		checkLookup(true)
		dial(t, p).Close()
		waitForConnections("3", "2")
		send(t, conn, "bmp-reach.pcap")
		waitForMetrics(t, r, map[string]string{`routes{exporter="127.0.0.1"}`: "17"}, "routes")
	})

	runBubble(t, "lookup", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration().(Configuration)
		p := NewMock(t, r, config)
		startWithoutListener(t, p)
		conn := dialPipe(t, p)

		send(t, conn, "bmp-init.pcap")
		send(t, conn, "bmp-peers-up.pcap")
		send(t, conn, "bmp-reach.pcap")
		send(t, conn, "bmp-eor.pcap")
		waitForMetrics(t, r, map[string]string{
			`routes{exporter="127.0.0.1"}`:                 "17",
			`prefixes_added_total{exporter="127.0.0.1"}`:   "10",
			`prefixes_removed_total{exporter="127.0.0.1"}`: "0",
			`prefixes_updated_total{exporter="127.0.0.1"}`: "7",
		}, "routes", "prefixes_")
		// All End-of-RIB are received.
		time.Sleep(readyDelay)

		lookup, _ := p.Lookup(t.Context(),
			netip.MustParseAddr("2001:db8:1::10"),
			netip.MustParseAddr("2001:db8::a"), netip.Addr{})
		if lookup.ASN != 174 {
			t.Errorf("Lookup() == %d, expected 174", lookup.ASN)
		}

		// Add another prefix
		p.lookupRIB(t.Context(), netip.MustParseAddr("127.0.0.1")).AddRoute(netip.MustParsePrefix("2001:db8:1::/64"), rawRoute{
			peer:       1,
			nlri:       nlri{family: bgp.RF_IPv4_UC},
			nextHop:    nextHop(netip.MustParseAddr("2001:db8::a")),
			attributes: routeAttributes{asn: 176},
			prefixLen:  64,
		})

		lookup, _ = p.Lookup(t.Context(),
			netip.MustParseAddr("2001:db8:1::10"),
			netip.MustParseAddr("2001:db8::a"), netip.Addr{})
		if lookup.ASN != 176 {
			t.Errorf("Lookup() == %d, expected 176", lookup.ASN)
		}
		lookup, _ = p.Lookup(t.Context(),
			netip.MustParseAddr("2001:db8:1::10"),
			netip.MustParseAddr("2001:db8::b"), netip.Addr{})
		if lookup.ASN != 174 {
			t.Errorf("Lookup() == %d, expected 174", lookup.ASN)
		}
	})

	t.Run("populate", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		p.PopulateRIB(t)

		lookup, _ := p.Lookup(t.Context(),
			netip.MustParseAddr("::ffff:192.0.2.2"),
			netip.MustParseAddr("::ffff:198.51.100.200"), netip.Addr{})
		if lookup.ASN != 174 {
			t.Errorf("Lookup() == %d, expected 174", lookup.ASN)
		}
		lookup, _ = p.Lookup(t.Context(),
			netip.MustParseAddr("::ffff:192.0.2.254"),
			netip.MustParseAddr("::ffff:198.51.100.200"), netip.Addr{})
		if lookup.ASN != 0 {
			t.Errorf("Lookup() == %d, expected 0", lookup.ASN)
		}
	})

	t.Run("LPM test", func(t *testing.T) {
		r := reporter.NewMock(t)
		config := DefaultConfiguration()
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		p.PopulateRIB(t)

		// Despite having the "wrong" nexthop, we select the more specific one.
		// This is not optimal, but performance is better this way and on a
		// proper network, all routers should know the more specific.
		lookup, _ := p.Lookup(t.Context(),
			netip.MustParseAddr("::ffff:192.168.145.10"),
			netip.MustParseAddr("::ffff:203.0.113.14"), netip.Addr{})
		expected := provider.LookupResult{
			ASN:     1234,
			ASPath:  []uint32{1234},
			NetMask: 22,
			NextHop: netip.MustParseAddr("::ffff:203.0.113.15"),
		}
		if diff := helpers.Diff(lookup, expected); diff != "" {
			t.Errorf("Lookup() (-got, +want):\n%s", diff)
		}
	})

	t.Run("check buffer size", func(t *testing.T) {
		getBufferSize := func(t *testing.T, r *reporter.Reporter) float64 {
			t.Helper()
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_", "buffer_size")
				if bufferSize, ok := gotMetrics[`buffer_size_bytes{exporter="127.0.0.1"}`]; ok {
					result, _ := strconv.ParseFloat(bufferSize, 32)
					return result
				}
			}
			t.Fatal("buffer size metric not found")
			return 0
		}

		// Without
		r := reporter.NewMock(t)
		config := DefaultConfiguration().(Configuration)
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn := dial(t, p)

		send(t, conn, "bmp-init.pcap")
		bufferSize1 := getBufferSize(t, r)

		// With
		r = reporter.NewMock(t)
		config = DefaultConfiguration().(Configuration)
		config.ReceiveBuffer = 100_000_000
		p = NewMock(t, r, config)
		helpers.StartStop(t, p)
		conn = dial(t, p)

		send(t, conn, "bmp-init.pcap")
		bufferSize2 := getBufferSize(t, r)

		if bufferSize2 < bufferSize1 {
			t.Fatalf("Buffer size was unchanged (%f <= %f)", bufferSize1, bufferSize2)
		}
	})
}

func TestPeerRemovalLockedDuration(t *testing.T) {
	r := reporter.NewMock(t)
	p := NewMock(t, r, DefaultConfiguration())
	p.PopulateRIB(t)

	c := p.ribs.Load().exporters[netip.MustParseAddr("127.0.0.1")]
	pkey := peerKey{ip: netip.MustParseAddr("::ffff:203.0.113.5")}
	p.addPeer(c, pkey)

	// Shards are locked in order: holding the last one blocks the flush.
	first := c.rib.shards[0]
	last := c.rib.shards[len(c.rib.shards)-1]
	last.mu.Lock()

	done := make(chan struct{})
	go func() {
		defer close(done)
		p.handlePeerDownNotification(c, pkey)
	}()

	// Wait for the flush to start.
	started := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if !first.mu.TryLock() {
			started = true
			break
		}
		first.mu.Unlock()
	}
	time.Sleep(50 * time.Millisecond)
	last.mu.Unlock()
	<-done
	if !started {
		t.Fatal("handlePeerDownNotification() did not start to flush the peer")
	}

	gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_",
		"locked_duration_seconds_sum", "locked_duration_seconds_count")
	if diff := helpers.Diff(gotMetrics[`locked_duration_seconds_count{reason="peer-removal"}`], "1"); diff != "" {
		t.Errorf("Number of peer removals (-got, +want):\n%s", diff)
	}
	sum := gotMetrics[`locked_duration_seconds_sum{reason="peer-removal"}`]
	if duration, err := strconv.ParseFloat(sum, 64); err != nil || duration < 0.05 {
		t.Errorf("Locked duration is %q, expected at least 0.05", sum)
	}
}

func TestEVPNWithoutPrefix(t *testing.T) {
	r := reporter.NewMock(t)
	p := NewMock(t, r, DefaultConfiguration())
	c := p.newConnection(nil, netip.MustParseAddr("127.0.0.1"))
	p.registerConnection(c)
	p.attachConnection(c)
	pkey := peerKey{ip: netip.MustParseAddr("::ffff:203.0.113.4")}

	// Type 2 routes
	macIP, err := bgp.NewEVPNMacIPAdvertisementRoute(
		bgp.NewRouteDistinguisherTwoOctetAS(65017, 104),
		bgp.EthernetSegmentIdentifier{},
		0,
		"00:53:00:00:00:01",
		netip.MustParseAddr("192.0.2.1"),
		[]uint32{100})
	if err != nil {
		t.Fatalf("NewEVPNMacIPAdvertisementRoute() error:\n%+v", err)
	}
	paths := []bgp.PathNLRI{{NLRI: macIP}}
	reach, err := bgp.NewPathAttributeMpReachNLRI(bgp.RF_EVPN, paths, netip.MustParseAddr("2001:db8::7"))
	if err != nil {
		t.Fatalf("NewPathAttributeMpReachNLRI() error:\n%+v", err)
	}
	unreach, err := bgp.NewPathAttributeMpUnreachNLRI(bgp.RF_EVPN, paths)
	if err != nil {
		t.Fatalf("NewPathAttributeMpUnreachNLRI() error:\n%+v", err)
	}
	for _, attr := range []bgp.PathAttributeInterface{reach, reach, unreach} {
		p.handleRouteMonitoring(c, pkey, &bmp.BMPRouteMonitoring{
			BGPUpdate: bgp.NewBGPUpdateMessage(nil, []bgp.PathAttributeInterface{attr}, nil),
		})
	}

	gotMetrics := r.GetMetrics("akvorado_outlet_routing_provider_bmp_", "routes", "prefixes_", "ignored_nlri")
	expectedMetrics := map[string]string{
		`routes{exporter="127.0.0.1"}`:                               "0",
		`prefixes_added_total{exporter="127.0.0.1"}`:                 "0",
		`prefixes_removed_total{exporter="127.0.0.1"}`:               "0",
		`prefixes_updated_total{exporter="127.0.0.1"}`:               "0",
		`ignored_nlri_total{exporter="127.0.0.1",type="l2vpn-evpn"}`: "3",
	}
	if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
		t.Errorf("Metrics (-got, +want):\n%s", diff)
	}

	// Also check that no routes have been stored.
	stored := 0
	for _, rs := range c.rib.shards {
		stored += len(rs.routes)
	}
	if diff := helpers.Diff(stored, 0); diff != "" {
		t.Errorf("Stored routes (-got, +want):\n%s", diff)
	}
}
