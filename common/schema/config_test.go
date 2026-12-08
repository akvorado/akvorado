// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema_test

import (
	"fmt"
	"testing"

	"akvorado/common/helpers"
	"akvorado/common/schema"
)

func TestCustomDictDeprecatedDecode(t *testing.T) {
	// The layout and the type of keys are not used anymore. Any value is
	// accepted.
	customDict := func(layout string) func() any {
		return func() any {
			return helpers.M{"custom-dictionaries": helpers.M{"test": helpers.M{
				"keys":       []helpers.M{{"name": "addr", "type": "UInt32"}},
				"attributes": []helpers.M{{"name": "role"}},
				"source":     "test.csv",
				"dimensions": []string{"SrcAddr"},
				"layout":     layout,
			}}}
		}
	}
	expected := schema.DefaultConfiguration()
	expected.CustomDictionaries = map[string]schema.CustomDict{
		"test": {
			Keys:       []schema.CustomDictKey{{Name: "addr"}},
			Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
			Source:     "test.csv",
			Dimensions: []string{"SrcAddr"},
		},
	}
	cases := helpers.ConfigurationDecodeCases{}
	for _, layout := range []string{"hashed", "complex_key_hashed", "ip_trie", "iptrie"} {
		cases = append(cases, helpers.ConfigurationDecodeCases{{
			Pos:           helpers.Mark(),
			Description:   fmt.Sprintf("%s layout", layout),
			Initial:       func() any { return schema.DefaultConfiguration() },
			Configuration: customDict(layout),
			Expected:      expected,
		}}...)
	}
	helpers.TestConfigurationDecode(t, cases)
}
