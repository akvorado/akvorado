// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package snmp

import (
	"net/netip"
	"testing"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/metadata/provider"
)

func TestHandles(t *testing.T) {
	cases := []struct {
		Description string
		CatchAll    bool
		Credentials map[string]Credentials
		Agents      map[netip.Addr]netip.Addr
		Expected    bool
	}{
		{
			Description: "default configuration, catch-all",
			CatchAll:    true,
			Expected:    true,
		}, {
			Description: "default configuration, not catch-all",
			Expected:    false,
		}, {
			Description: "matching credentials",
			Credentials: map[string]Credentials{
				"192.0.2.0/24": {Communities: []string{"private"}},
			},
			Expected: true,
		}, {
			Description: "non-matching credentials",
			Credentials: map[string]Credentials{
				"198.51.100.0/24": {Communities: []string{"private"}},
			},
			Expected: false,
		}, {
			Description: "explicit default credentials",
			Credentials: map[string]Credentials{
				"::/0": {Communities: []string{"private"}},
			},
			Expected: true,
		}, {
			Description: "matching agent",
			Agents: map[netip.Addr]netip.Addr{
				netip.MustParseAddr("192.0.2.1"): netip.MustParseAddr("192.0.2.2"),
			},
			Expected: true,
		},
	}
	exporter := netip.MustParseAddr("::ffff:192.0.2.1")
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			config := DefaultConfiguration().(Configuration)
			if tc.Credentials != nil {
				config.Credentials = helpers.MustNewSubnetMap(tc.Credentials)
			}
			if tc.Agents != nil {
				config.Agents = tc.Agents
			}
			p, err := config.New(t.Context(), reporter.NewMock(t), provider.Options{CatchAll: tc.CatchAll})
			if err != nil {
				t.Fatalf("New() error:\n%+v", err)
			}
			got := p.(*Provider).handles(exporter)
			if diff := helpers.Diff(got, tc.Expected); diff != "" {
				t.Fatalf("handles() (-got, +want):\n%s", diff)
			}
			if !tc.Expected {
				_, err := p.Query(t.Context(), provider.Query{ExporterIP: exporter, IfIndex: 10})
				if diff := helpers.Diff(err, provider.ErrSkipProvider); diff != "" {
					t.Fatalf("Query() (-got, +want):\n%s", diff)
				}
			}
		})
	}
}
