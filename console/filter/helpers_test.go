// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package filter

import (
	"testing"

	"akvorado/common/helpers"
)

func TestParseMAC(t *testing.T) {
	cases := []struct {
		Input    string
		Expected string
		OK       bool
	}{
		// Valid formats
		{Input: "00:11:22:33:44:55", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "00-11-22-33-44-55", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "00.11.22.33.44.55", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "0011.2233.4455", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "0011-2233-4455", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "0011:2233:4455", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "001122-334455", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "001122334455", Expected: "00:11:22:33:44:55", OK: true},
		{Input: "AA:bb:Cc:dD:EE:ff", Expected: "aa:bb:cc:dd:ee:ff", OK: true},
		{Input: "AABBCCDDEEFF", Expected: "aa:bb:cc:dd:ee:ff", OK: true},

		// Odd group size
		{Input: "0:1:2:3:4:5:6:7:8:9:a:b"},
		{Input: "001.122.334.455"},
		{Input: "00112233445:"},

		// Wrong number of digits
		{Input: ""},
		{Input: ":"},
		{Input: "0011223344"},
		{Input: "00112233445566"},
		{Input: "00:11:22:33:44"},
		{Input: "00:11:22:33:44:55:66"},
		{Input: "00:11:22:33:44:55:"},
		{Input: ":00:11:22:33:44:55"},
		{Input: "001122334455:"},
		{Input: "0011.22.33.44.55"},
		{Input: "00:11-22:33:44:55"},

		// Groups of different sizes
		{Input: "0011:22:3344"},
		{Input: "00:11:22:33:44:5566"},

		// Not hexadecimal
		{Input: "00:11:22:33:44:5g"},
		{Input: "00112233445z"},
		{Input: "0011:2-33:4455"},
		{Input: "0011.2233.44 5"},
	}
	for _, tc := range cases {
		got, ok := parseMAC(tc.Input)
		if diff := helpers.Diff(ok, tc.OK); diff != "" {
			t.Errorf("parseMAC(%q) ok (-got, +want):\n%s", tc.Input, diff)
			continue
		}
		if diff := helpers.Diff(got, tc.Expected); diff != "" {
			t.Errorf("parseMAC(%q) (-got, +want):\n%s", tc.Input, diff)
		}
	}
}
