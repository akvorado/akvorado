// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package gnmi

import (
	"net/netip"
	"testing"

	"akvorado/common/helpers"
	"akvorado/common/reporter"
	"akvorado/outlet/metadata/provider"
)

func TestHandles(t *testing.T) {
	cases := []struct {
		Description              string
		CatchAll                 bool
		AuthenticationParameters map[string]AuthenticationParameter
		Targets                  map[string]netip.Addr
		Expected                 bool
	}{
		{
			Description: "default configuration, catch-all",
			CatchAll:    true,
			Expected:    true,
		}, {
			Description: "default configuration, not catch-all",
			Expected:    false,
		}, {
			Description: "matching authentication parameters",
			AuthenticationParameters: map[string]AuthenticationParameter{
				"192.0.2.0/24": {Username: "admin", Password: "admin"},
			},
			Expected: true,
		}, {
			Description: "non-matching authentication parameters",
			AuthenticationParameters: map[string]AuthenticationParameter{
				"198.51.100.0/24": {Username: "admin", Password: "admin"},
			},
			Expected: false,
		}, {
			Description: "explicit default authentication parameters",
			AuthenticationParameters: map[string]AuthenticationParameter{
				"::/0": {Username: "admin", Password: "admin"},
			},
			Expected: true,
		}, {
			Description: "matching target",
			Targets: map[string]netip.Addr{
				"192.0.2.0/24": netip.MustParseAddr("192.0.2.254"),
			},
			Expected: true,
		},
	}
	exporter := netip.MustParseAddr("::ffff:192.0.2.1")
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			config := DefaultConfiguration().(Configuration)
			if tc.AuthenticationParameters != nil {
				config.AuthenticationParameters = helpers.MustNewSubnetMap(tc.AuthenticationParameters)
			}
			if tc.Targets != nil {
				config.Targets = helpers.MustNewSubnetMap(tc.Targets)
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
