// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
)

func TestReadProxyHeader(t *testing.T) {
	// serve returns the server side of a connection receiving some data.
	serve := func(t *testing.T, data []byte) *net.TCPConn {
		t.Helper()
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("Listen() error:\n%+v", err)
		}
		defer listener.Close()
		client, err := net.Dial("tcp", listener.Addr().String())
		if err != nil {
			t.Fatalf("Dial() error:\n%+v", err)
		}
		server, err := listener.Accept()
		if err != nil {
			t.Fatalf("Accept() error:\n%+v", err)
		}
		t.Cleanup(func() { server.Close() })
		go func() {
			defer client.Close()
			// Send slowly to get incomplete headers.
			for len(data) > 0 {
				n := min(len(data), 5)
				client.Write(data[:n])
				data = data[n:]
				time.Sleep(100 * time.Microsecond)
			}
		}()
		return server.(*net.TCPConn)
	}
	const remote = "203.0.113.1"
	// All the captures end with the message from this one.
	payload := helpers.ReadPcapL4(t, path.Join("testdata", "bmp-init.pcap"))

	valid := []struct {
		Pcap     string
		Version  string
		Auto     string
		Required string // empty when an error is expected
	}{
		{"bmp-init.pcap", "none", remote, ""},
		{"bmp-proxy-v1-ipv4.pcap", "v1", "192.0.2.1", "192.0.2.1"},
		{"bmp-proxy-v1-ipv6.pcap", "v1", "2001:db8::1", "2001:db8::1"},
		{"bmp-proxy-v1-unknown.pcap", "v1", remote, ""},
		{"bmp-proxy-v2-ipv4.pcap", "v2", "192.0.2.1", "192.0.2.1"},
		{"bmp-proxy-v2-ipv4-tlv.pcap", "v2", "192.0.2.1", "192.0.2.1"},
		{"bmp-proxy-v2-ipv4-udp.pcap", "v2", remote, ""},
		{"bmp-proxy-v2-ipv6.pcap", "v2", "2001:db8::1", "2001:db8::1"},
		{"bmp-proxy-v2-local.pcap", "v2", remote, ""},
		{"bmp-proxy-v2-unspec.pcap", "v2", remote, ""},
	}
	for _, tc := range valid {
		for mode, expected := range map[ProxyProtocol]string{
			ProxyProtocolAuto:    tc.Auto,
			ProxyProtocolEnabled: tc.Required,
		} {
			t.Run(fmt.Sprintf("%s, %s", tc.Pcap, mode), func(t *testing.T) {
				server := serve(t, helpers.ReadPcapL4(t, path.Join("testdata", tc.Pcap)))
				got, version, err := readProxyHeader(server, netip.MustParseAddr(remote), mode)
				if err != nil {
					if expected != "" {
						t.Fatalf("readProxyHeader() error:\n%+v", err)
					}
					return
				}
				if expected == "" {
					t.Fatalf("readProxyHeader() == %s, expected an error", got)
				}
				if diff := helpers.Diff(got.String(), expected); diff != "" {
					t.Errorf("readProxyHeader() (-got, +want):\n%s", diff)
				}
				if diff := helpers.Diff(version, tc.Version); diff != "" {
					t.Errorf("readProxyHeader() version (-got, +want):\n%s", diff)
				}
				remaining, err := io.ReadAll(server)
				if err != nil {
					t.Fatalf("ReadAll() error:\n%+v", err)
				}
				if diff := helpers.Diff(remaining, payload); diff != "" {
					t.Errorf("ReadAll() (-got, +want):\n%s", diff)
				}
			})
		}
	}

	invalid := []struct {
		Name   string
		Header string
	}{
		{"v1, invalid prefix", "PROXI TCP4 192.0.2.1 192.0.2.2 1024 10179\r\n"},
		{"v1, wrong family", "PROXY TCP4 2001:db8::1 2001:db8::2 1024 10179\r\n"},
		{"v1, invalid address", "PROXY TCP4 192.0.2 192.0.2.2 1024 10179\r\n"},
		{"v1, zone", "PROXY TCP6 fe80::1%eth0 fe80::2 1024 10179\r\n"},
		{"v1, missing fields", "PROXY TCP4 192.0.2.1\r\n"},
		{"v1, unknown protocol", "PROXY UDP4 192.0.2.1 192.0.2.2 1024 10179\r\n"},
		{"v1, too long", fmt.Sprintf("PROXY %s\r\n", strings.Repeat("A", 100))},
		{"v2, too short", proxyV2Signature + "\x21\x11\x00\x04\xc0\x00\x02\x01"},
		{"v2, unknown version", proxyV2Signature + "\x31\x11\x00\x00"},
		{"v2, unknown command", proxyV2Signature + "\x22\x11\x00\x00"},
		{"v2, invalid signature", "\r\n\r\n\x00\r\nQUIX\n\x21\x11\x00\x00"},
	}
	for _, tc := range invalid {
		t.Run(tc.Name, func(t *testing.T) {
			server := serve(t, slices.Concat([]byte(tc.Header), payload))
			got, _, err := readProxyHeader(server, netip.MustParseAddr(remote), ProxyProtocolAuto)
			if err == nil {
				t.Fatalf("readProxyHeader() == %s, expected an error", got)
			}
		})
	}

	t.Run("disabled", func(t *testing.T) {
		data := helpers.ReadPcapL4(t, path.Join("testdata", "bmp-proxy-v1-ipv4.pcap"))
		server := serve(t, data)
		got, version, err := readProxyHeader(server, netip.MustParseAddr(remote), ProxyProtocolDisabled)
		if err != nil {
			t.Fatalf("readProxyHeader() error:\n%+v", err)
		}
		if diff := helpers.Diff(got.String(), remote); diff != "" {
			t.Errorf("readProxyHeader() (-got, +want):\n%s", diff)
		}
		if diff := helpers.Diff(version, "none"); diff != "" {
			t.Errorf("readProxyHeader() version (-got, +want):\n%s", diff)
		}
		remaining, err := io.ReadAll(server)
		if err != nil {
			t.Fatalf("ReadAll() error:\n%+v", err)
		}
		if diff := helpers.Diff(remaining, data); diff != "" {
			t.Errorf("ReadAll() (-got, +want):\n%s", diff)
		}
	})

	for _, mode := range []ProxyProtocol{ProxyProtocolAuto, ProxyProtocolEnabled} {
		t.Run(fmt.Sprintf("no data, %s", mode), func(t *testing.T) {
			got, version, err := readProxyHeader(serve(t, nil), netip.MustParseAddr(remote), mode)
			if err != nil {
				t.Fatalf("readProxyHeader() error:\n%+v", err)
			}
			if diff := helpers.Diff(got.String(), remote); diff != "" {
				t.Errorf("readProxyHeader() (-got, +want):\n%s", diff)
			}
			if diff := helpers.Diff(version, "none"); diff != "" {
				t.Errorf("readProxyHeader() version (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestProxyProtocol(t *testing.T) {
	start := func(t *testing.T, mode ProxyProtocol) (*Provider, *reporter.Reporter) {
		t.Helper()
		r := reporter.NewMock(t)
		config := DefaultConfiguration().(Configuration)
		config.ProxyProtocol = mode
		p := NewMock(t, r, config)
		helpers.StartStop(t, p)
		return p, r
	}
	connect := func(t *testing.T, p *Provider, header string) net.Conn {
		t.Helper()
		conn, err := net.Dial("tcp", p.LocalAddr().String())
		if err != nil {
			t.Fatalf("Dial() error:\n%+v", err)
		}
		t.Cleanup(func() { conn.Close() })
		if _, err := io.WriteString(conn, header); err != nil {
			t.Fatalf("Write() error:\n%+v", err)
		}
		return conn
	}
	send := func(t *testing.T, conn net.Conn, pcaps ...string) {
		t.Helper()
		for _, pcap := range pcaps {
			if _, err := conn.Write(helpers.ReadPcapL4(t, path.Join("testdata", pcap))); err != nil {
				t.Fatalf("Write() error:\n%+v", err)
			}
		}
	}
	check := func(t *testing.T, r *reporter.Reporter, expected map[string]string, filters ...string) {
		t.Helper()
		var diff string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			diff = helpers.Diff(r.GetMetrics("akvorado_outlet_routing_provider_bmp_", filters...), expected)
			if diff == "" {
				return
			}
		}
		t.Fatalf("Metrics (-got, +want):\n%s", diff)
	}

	t.Run("several exporters", func(t *testing.T) {
		p, r := start(t, ProxyProtocolAuto)
		for _, pcap := range []string{"bmp-proxy-v1-ipv4.pcap", "bmp-proxy-v2-ipv6.pcap", "bmp-init.pcap"} {
			send(t, connect(t, p, ""), pcap, "bmp-peers-up.pcap")
		}
		check(t, r, map[string]string{
			`peers{exporter="127.0.0.1"}`:                                  "4",
			`peers{exporter="192.0.2.1"}`:                                  "4",
			`peers{exporter="2001:db8::1"}`:                                "4",
			`closed_connections_total{exporter="127.0.0.1"}`:               "0",
			`closed_connections_total{exporter="192.0.2.1"}`:               "0",
			`closed_connections_total{exporter="2001:db8::1"}`:             "0",
			`opened_connections_total{exporter="127.0.0.1"}`:               "1",
			`opened_connections_total{exporter="192.0.2.1"}`:               "1",
			`opened_connections_total{exporter="2001:db8::1"}`:             "1",
			`proxy_connections_total{exporter="127.0.0.1",version="none"}`: "1",
			`proxy_connections_total{exporter="192.0.2.1",version="v1"}`:   "1",
			`proxy_connections_total{exporter="2001:db8::1",version="v2"}`: "1",
		}, "peers", "opened_connections_total", "closed_connections_total", "proxy_connections_total", "errors_total")
		if diff := helpers.Diff(len(p.ribs.Load().exporters), 3); diff != "" {
			t.Errorf("Number of RIBs (-got, +want):\n%s", diff)
		}
	})

	t.Run("missing header", func(t *testing.T) {
		p, r := start(t, ProxyProtocolEnabled)
		conn := connect(t, p, "\x03\x00\x00\x00\x06\x04")
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("Read() error:\n%+v\nexpected a closed connection", err)
		}
		check(t, r, map[string]string{
			`errors_total{error="invalid PROXY header",exporter="127.0.0.1"}`: "1",
		}, "errors_total")
	})

	t.Run("invalid header", func(t *testing.T) {
		p, r := start(t, ProxyProtocolAuto)
		connect(t, p, "PROXY TCP4 192.0.2 192.0.2.2 1024 10179\r\n")
		check(t, r, map[string]string{
			`errors_total{error="invalid PROXY header",exporter="127.0.0.1"}`: "1",
		}, "errors_total", "proxy_connections_total")
	})

	t.Run("disabled", func(t *testing.T) {
		p, r := start(t, ProxyProtocolDisabled)
		connect(t, p, "PROXY TCP4 192.0.2.10 192.0.2.2 1024 10179\r\n")
		check(t, r, map[string]string{
			`errors_total{error="cannot decode BMP header",exporter="127.0.0.1"}`: "1",
		}, "errors_total")
	})

	t.Run("stop with a silent connection", func(t *testing.T) {
		p, _ := start(t, ProxyProtocolAuto)
		connect(t, p, "")
		connect(t, p, "PROXY ")
		time.Sleep(20 * time.Millisecond) // wait for the connection to be accepted
		done := make(chan error, 1)
		go func() { done <- p.Stop() }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Stop() error:\n%+v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Stop() is blocked by a silent connection")
		}
	})
}
