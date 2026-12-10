// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package snmp

import (
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/slayercat/GoSNMPServer"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/metadata/provider"
)

func TestPoller(t *testing.T) {
	lo := netip.MustParseAddr("::ffff:127.0.0.1")
	cases := []struct {
		Description string
		Config      Configuration
		ExporterIP  netip.Addr
	}{
		{
			Description: "SNMPv2",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
		}, {
			Description: "SNMPv2 with several communities, first",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private", "private1"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
		}, {
			Description: "SNMPv2 with several communities, last",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private1", "private"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
		}, {
			Description: "SNMPv2 with partial communities, first",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private-partial", "private"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
		}, {
			Description: "SNMPv2 with partial communities, last",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private", "private-partial"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
		}, {
			Description: "SNMPv2 with agent mapping",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {Communities: []string{"private"}},
				}),
				Agents: map[netip.Addr]netip.Addr{
					netip.MustParseAddr("192.0.2.1"): lo,
				},
			},
			ExporterIP: netip.MustParseAddr("::ffff:192.0.2.1"),
		}, {
			Description: "SNMPv3",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {
						UserName:                 "alfred",
						AuthenticationProtocol:   AuthProtocol(gosnmp.MD5),
						AuthenticationPassphrase: "hello",
						PrivacyProtocol:          PrivProtocol(gosnmp.AES),
						PrivacyPassphrase:        "bye",
						ContextName:              "private",
					},
				}),
			},
		}, {
			Description: "SNMPv3 no priv",
			Config: Configuration{
				PollerRetries: 2,
				PollerTimeout: 100 * time.Millisecond,
				Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
					"::/0": {
						UserName:                 "alfred-nopriv",
						AuthenticationProtocol:   AuthProtocol(gosnmp.MD5),
						AuthenticationPassphrase: "hello",
						PrivacyProtocol:          PrivProtocol(gosnmp.NoPriv),
						ContextName:              "private",
					},
				}),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			if !tc.ExporterIP.IsValid() {
				tc.ExporterIP = lo
			}
			r := reporter.NewMock(t)

			// Start a new SNMP server
			master := GoSNMPServer.MasterAgent{
				// Logger: GoSNMPServer.NewDefaultLogger(),
				SecurityConfig: GoSNMPServer.SecurityConfig{
					AuthoritativeEngineBoots: 10,
					Users: []gosnmp.UsmSecurityParameters{
						{
							UserName:                 "alfred",
							AuthenticationProtocol:   gosnmp.MD5,
							AuthenticationPassphrase: "hello",
							PrivacyProtocol:          gosnmp.AES,
							PrivacyPassphrase:        "bye",
						}, {
							UserName:                 "alfred-nopriv",
							AuthenticationProtocol:   gosnmp.MD5,
							AuthenticationPassphrase: "hello",
							PrivacyProtocol:          gosnmp.NoPriv,
						},
					},
				},
				SubAgents: []*GoSNMPServer.SubAgent{
					{
						CommunityIDs: []string{"private-partial"},
						OIDs: []*GoSNMPServer.PDUValueControlItem{
							{
								OID:  "1.3.6.1.2.1.1.5.0",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "exporter62", nil
								},
							},
						},
					},
					{
						CommunityIDs: []string{"private"},
						OIDs: []*GoSNMPServer.PDUValueControlItem{
							{
								OID:  "1.3.6.1.2.1.1.5.0",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "exporter62", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.2.2.1.2.641",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/0", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.2.2.1.2.642",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/1", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.2.2.1.2.643",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/2", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.2.2.1.2.645",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Correct description", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.1.641",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/0", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.1.642",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/1", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.1.643",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/2", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.1.645",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/5", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.15.641",
								Type: gosnmp.Gauge32,
								OnGet: func() (any, error) {
									return uint(10000), nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.15.642",
								Type: gosnmp.Gauge32,
								OnGet: func() (any, error) {
									return uint(20000), nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.15.643",
								Type: gosnmp.Gauge32,
								OnGet: func() (any, error) {
									return uint(10000), nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.15.645",
								Type: gosnmp.Gauge32,
								OnGet: func() (any, error) {
									return uint(1000), nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.18.641",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Transit", nil
								},
							},
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.18.642",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Peering", nil
								},
							},
							// ifAlias.643 missing
							{
								OID:  "1.3.6.1.2.1.31.1.1.1.18.645",
								Type: gosnmp.OctetString,
								OnGet: func() (any, error) {
									return "Gi0/0/0/5", nil
								},
							},
						},
					},
				},
			}
			server := GoSNMPServer.NewSNMPServer(master)
			if err := server.ListenUDP("udp", ":0"); err != nil {
				t.Fatalf("ListenUDP() err:\n%+v", err)
			}
			_, portStr, err := net.SplitHostPort(server.Address().String())
			if err != nil {
				panic(err)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil {
				panic(err)
			}
			r.Debug().Int("port", port).Msg("SNMP server listening")
			go server.ServeForever()
			defer server.Shutdown()

			got := []string{}
			config := tc.Config
			config.Ports = helpers.MustNewSubnetMap(map[string]uint16{
				"::/0": uint16(port),
			})
			p, err := config.New(t.Context(), r)
			if err != nil {
				t.Fatalf("New() error:\n%+v", err)
			}

			// Collect results from all queries
			answer, _ := p.Query(t.Context(), provider.Query{ExporterIP: tc.ExporterIP, IfIndex: 641})
			got = append(got, fmt.Sprintf("%v %s %s %d %s %s %d",
				answer.Found, tc.ExporterIP.Unmap().String(), answer.Exporter.Name,
				641, answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))
			answer, _ = p.Query(t.Context(), provider.Query{ExporterIP: tc.ExporterIP, IfIndex: 642})
			got = append(got, fmt.Sprintf("%v %s %s %d %s %s %d",
				answer.Found, tc.ExporterIP.Unmap().String(), answer.Exporter.Name,
				642, answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))
			answer, _ = p.Query(t.Context(), provider.Query{ExporterIP: tc.ExporterIP, IfIndex: 643})
			got = append(got, fmt.Sprintf("%v %s %s %d %s %s %d",
				answer.Found, tc.ExporterIP.Unmap().String(), answer.Exporter.Name,
				643, answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))
			answer, _ = p.Query(t.Context(), provider.Query{ExporterIP: tc.ExporterIP, IfIndex: 644})
			got = append(got, fmt.Sprintf("%v %s %s %d %s %s %d",
				answer.Found, tc.ExporterIP.Unmap().String(), answer.Exporter.Name,
				644, answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))
			answer, _ = p.Query(t.Context(), provider.Query{ExporterIP: tc.ExporterIP, IfIndex: 645})
			got = append(got, fmt.Sprintf("%v %s %s %d %s %s %d",
				answer.Found, tc.ExporterIP.Unmap().String(), answer.Exporter.Name,
				645, answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))

			exporterStr := tc.ExporterIP.Unmap().String()
			time.Sleep(50 * time.Millisecond)
			if diff := helpers.Diff(got, []string{
				fmt.Sprintf(`true %s exporter62 641 Gi0/0/0/0 Transit 10000`, exporterStr),
				fmt.Sprintf(`true %s exporter62 642 Gi0/0/0/1 Peering 20000`, exporterStr),
				fmt.Sprintf(`true %s exporter62 643 Gi0/0/0/2  10000`, exporterStr), // no ifAlias
				fmt.Sprintf(`false %s  644   0`, exporterStr),
				fmt.Sprintf(`true %s exporter62 645 Gi0/0/0/5 Correct description 1000`, exporterStr),
			}); diff != "" {
				t.Fatalf("Poll() (-got, +want):\n%s", diff)
			}

			gotMetrics := r.GetMetrics("akvorado_outlet_metadata_provider_snmp_poller_", "error_", "success_", "v3_cache_")
			expectedMetrics := map[string]string{
				fmt.Sprintf(`error_requests_total{error="ifalias missing",exporter="%s"}`, exporterStr): "2", // 643+644
				fmt.Sprintf(`error_requests_total{error="ifdescr missing",exporter="%s"}`, exporterStr): "1", // 644
				fmt.Sprintf(`error_requests_total{error="ifname missing",exporter="%s"}`, exporterStr):  "1", // 644
				fmt.Sprintf(`error_requests_total{error="ifspeed missing",exporter="%s"}`, exporterStr): "1", // 644
				fmt.Sprintf(`success_requests_total{exporter="%s"}`, exporterStr):                       "4", // 641+642+643+645
			}
			// For SNMPv3, expect one cache miss (first poll) and four hits.
			if cred, ok := tc.Config.Credentials.Lookup(tc.ExporterIP); ok && cred.UserName != "" {
				expectedMetrics[fmt.Sprintf(`v3_cache_hits_total{exporter="%s"}`, exporterStr)] = "4"
				expectedMetrics[fmt.Sprintf(`v3_cache_misses_total{exporter="%s"}`, exporterStr)] = "1"
			}
			if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
				t.Fatalf("Metrics (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestPollerSROS(t *testing.T) {
	r := reporter.NewMock(t)
	oid := func(o string, kind gosnmp.Asn1BER, value any) *GoSNMPServer.PDUValueControlItem {
		return &GoSNMPServer.PDUValueControlItem{
			OID:   o,
			Type:  kind,
			OnGet: func() (any, error) { return value, nil },
		}
	}
	master := GoSNMPServer.MasterAgent{
		SubAgents: []*GoSNMPServer.SubAgent{
			{
				CommunityIDs: []string{"private"},
				OIDs: []*GoSNMPServer.PDUValueControlItem{
					oid("1.3.6.1.2.1.1.5.0", gosnmp.OctetString, "edge1"),
					// Global index 1: Base (1), interface 3
					oid("1.3.6.1.4.1.6527.3.1.2.3.37.1.1.1", gosnmp.Gauge32, uint(1)),
					oid("1.3.6.1.4.1.6527.3.1.2.3.37.1.2.1", gosnmp.Integer, 3),
					oid("1.3.6.1.4.1.6527.3.1.2.3.4.1.4.1.3", gosnmp.OctetString, "router-a"),
					oid("1.3.6.1.4.1.6527.3.1.2.3.4.1.34.1.3", gosnmp.OctetString, "Core: router-a"),
					oid("1.3.6.1.4.1.6527.3.1.2.3.54.1.103.1.3", gosnmp.Counter64, uint64(100_000_000_000)),
					// Global index 257: VPRN (2), interface 2, empty description
					oid("1.3.6.1.4.1.6527.3.1.2.3.37.1.1.257", gosnmp.Gauge32, uint(2)),
					oid("1.3.6.1.4.1.6527.3.1.2.3.37.1.2.257", gosnmp.Integer, 2),
					oid("1.3.6.1.4.1.6527.3.1.2.3.4.1.4.2.2", gosnmp.OctetString, "cogent-1"),
					oid("1.3.6.1.4.1.6527.3.1.2.3.4.1.34.2.2", gosnmp.OctetString, ""),
					oid("1.3.6.1.4.1.6527.3.1.2.3.54.1.103.2.2", gosnmp.Counter64, uint64(10_000_000_000)),
					// Global index 258: deleted interface, no mapping
				},
			},
		},
	}
	server := GoSNMPServer.NewSNMPServer(master)
	if err := server.ListenUDP("udp", "127.0.0.1:0"); err != nil {
		t.Fatalf("ListenUDP() err:\n%+v", err)
	}
	_, portStr, err := net.SplitHostPort(server.Address().String())
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		panic(err)
	}
	go server.ServeForever()
	defer server.Shutdown()

	config := Configuration{
		PollerRetries: 2,
		PollerTimeout: 100 * time.Millisecond,
		Credentials: helpers.MustNewSubnetMap(map[string]Credentials{
			"::/0": {Communities: []string{"private"}},
		}),
		Ports: helpers.MustNewSubnetMap(map[string]uint16{
			"::/0": uint16(port),
		}),
	}
	p, err := config.New(t.Context(), r)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}

	lo := netip.MustParseAddr("::ffff:127.0.0.1")
	got := []string{}
	for _, ifIndex := range []uint{1, 257, 258} {
		answer, _ := p.Query(t.Context(), provider.Query{ExporterIP: lo, IfIndex: ifIndex})
		got = append(got, fmt.Sprintf("%v %s %d %s %s %d",
			answer.Found, answer.Exporter.Name, ifIndex,
			answer.Interface.Name, answer.Interface.Description, answer.Interface.Speed))
	}
	if diff := helpers.Diff(got, []string{
		"true edge1 1 router-a Core: router-a 100000",
		"true edge1 257 cogent-1  10000",
		"false  258   0",
	}); diff != "" {
		t.Fatalf("Poll() (-got, +want):\n%s", diff)
	}

	gotMetrics := r.GetMetrics("akvorado_outlet_metadata_provider_snmp_poller_", "error_", "success_")
	expectedMetrics := map[string]string{
		`error_requests_total{error="ifdescr missing",exporter="127.0.0.1"}`: "1", // 258
		`error_requests_total{error="ifname missing",exporter="127.0.0.1"}`:  "1", // 258
		`error_requests_total{error="ifalias missing",exporter="127.0.0.1"}`: "1", // 258
		`error_requests_total{error="ifspeed missing",exporter="127.0.0.1"}`: "1", // 258
		`success_requests_total{exporter="127.0.0.1"}`:                       "2", // 1+257
	}
	if diff := helpers.Diff(gotMetrics, expectedMetrics); diff != "" {
		t.Fatalf("Metrics (-got, +want):\n%s", diff)
	}
}
