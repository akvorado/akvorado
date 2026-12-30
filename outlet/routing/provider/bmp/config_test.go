// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package bmp

import (
	"testing"

	"akvorado/common/helpers"
)

func TestDefaultConfiguration(t *testing.T) {
	if err := helpers.Validate.Struct(DefaultConfiguration()); err != nil {
		t.Fatalf("validate.Struct() error:\n%+v", err)
	}
}

func TestConfigurationDecodeProxyProtocol(t *testing.T) {
	for input, expected := range map[string]ProxyProtocol{
		"auto":     ProxyProtocolAuto,
		"disabled": ProxyProtocolDisabled,
		"enabled":  ProxyProtocolEnabled,
	} {
		var got ProxyProtocol
		if err := got.UnmarshalText([]byte(input)); err != nil {
			t.Fatalf("UnmarshalText(%q) error:\n%+v", input, err)
		}
		if diff := helpers.Diff(got, expected); diff != "" {
			t.Errorf("UnmarshalText(%q) (-got, +want):\n%s", input, diff)
		}
	}
}
