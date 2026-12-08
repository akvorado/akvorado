// SPDX-FileCopyrightText: 2023 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package schema_test

import (
	"testing"

	"akvorado/common/helpers"
	"akvorado/common/schema"
)

func TestEnableDisableColumns(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.Enabled = []schema.ColumnKey{schema.ColumnDstVlan, schema.ColumnSrcVlan}
	config.Disabled = []schema.ColumnKey{schema.ColumnSrcCountry, schema.ColumnDstCountry}
	c, err := schema.New(config)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}

	if column, ok := c.LookupColumnByKey(schema.ColumnDstVlan); !ok {
		t.Fatal("DstVlan not found")
	} else if column.Disabled {
		t.Fatal("DstVlan is still disabled")
	}

	if column, ok := c.LookupColumnByKey(schema.ColumnDstCountry); !ok {
		t.Fatal("DstCountry not found")
	} else if !column.Disabled {
		t.Fatal("DstCountry is not disabled")
	}
}

func TestDisableForbiddenColumns(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.Disabled = []schema.ColumnKey{schema.ColumnDst1stAS}
	if _, err := schema.New(config); err == nil {
		t.Fatal("New() did not error")
	}
}

func TestCustomDictionaries(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{
			{Name: "SrcAddr"},
		},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "string", Label: "DimensionAttribute"},
			{Name: "role", Type: "string"},
		},
		Source:     "test.csv",
		Dimensions: []string{"SrcAddr", "DstAddr"},
	}

	s, err := schema.New(config)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}

	// Test if SrcAddrAttribute and DstAddrAttribute are in s.columns
	srcFound := false
	dstFound := false
	srcRoleFound := false
	dstRoleFound := false

	// Check if srcAddrAttribute and dstAddrAttribute are in s.columns, and have the correct type
	for _, column := range s.Columns() {
		if column.Name == "SrcAddrDimensionAttribute" {
			srcFound = true
			if column.ClickHouseType != "LowCardinality(string)" {
				t.Fatalf("SrcAddrDimensionAttribute should be LowCardinality(string), is %s", column.ClickHouseType)
			}
		}
		if column.Name == "DstAddrDimensionAttribute" {
			dstFound = true
			if column.ClickHouseType != "LowCardinality(string)" {
				t.Fatalf("DstAddrDimensionAttribute should be LowCardinality(string), is %s", column.ClickHouseType)
			}
		}
		// This part only tests default dimension name generation
		if column.Name == "SrcAddrRole" {
			srcRoleFound = true
		}
		if column.Name == "DstAddrRole" {
			dstRoleFound = true
		}

	}

	if !srcFound {
		t.Fatal("SrcAddrDimensionAttribute not found")
	}
	if !dstFound {
		t.Fatal("DstAddrDimensionAttribute not found")
	}
	if !srcRoleFound {
		t.Fatal("SrcAddrRole not found")
	}
	if !dstRoleFound {
		t.Fatal("DstAddrRole not found")
	}
}

func TestCustomDictionariesMatcher(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{
			{Name: "exporter", MatchDimension: "ExporterAddress"},
			{Name: "interface", MatchDimensionSuffix: "Name"},
		},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "string", Label: "DimensionAttribute"},
		},
		Source:     "test.csv",
		Dimensions: []string{"OutIf", "InIf"},
	}

	s, err := schema.New(config)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}

	// Test if SrcAddrAttribute and DstAddrAttribute are in s.columns
	outFound := false
	inFound := false

	// Check if srcAddrAttribute and dstAddrAttribute are in s.columns, and have the correct type
	for _, column := range s.Columns() {
		if column.Name == "OutIfDimensionAttribute" {
			outFound = true
			if column.ClickHouseType != "LowCardinality(string)" {
				t.Fatalf("OutIfDimensionAttribute should be LowCardinality(string), is %s", column.ClickHouseType)
			}
		}
		if column.Name == "InIfDimensionAttribute" {
			inFound = true
			if column.ClickHouseType != "LowCardinality(string)" {
				t.Fatalf("InIfDimensionAttribute should be LowCardinality(string), is %s", column.ClickHouseType)
			}
		}
	}

	if !outFound {
		t.Fatal("OutIfDimensionAttribute not found")
	}
	if !inFound {
		t.Fatal("InIfDimensionAttribute not found")
	}

	outColumn, _ := s.LookupColumnByName("OutIfDimensionAttribute")
	inColumn, _ := s.LookupColumnByName("InIfDimensionAttribute")
	expected := []schema.CustomDictLookup{
		{
			Dictionary: "test",
			Keys:       []schema.ColumnKey{schema.ColumnExporterAddress, schema.ColumnOutIfName},
			Attributes: []schema.ColumnKey{outColumn.Key},
		}, {
			Dictionary: "test",
			Keys:       []schema.ColumnKey{schema.ColumnExporterAddress, schema.ColumnInIfName},
			Attributes: []schema.ColumnKey{inColumn.Key},
		},
	}
	if diff := helpers.Diff(s.CustomDictLookups(), expected); diff != "" {
		t.Fatalf("CustomDictLookups() (-got, +want):\n%s", diff)
	}
}

func TestCustomDictUnknownColumnErr(t *testing.T) {
	for _, tc := range []struct {
		description string
		dict        schema.CustomDict
		expected    string
	}{
		{
			description: "unknown column",
			dict: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "addr"}},
				Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
				Dimensions: []string{"OutIf"},
			},
			expected: `custom dictionary test cannot match column "OutIf"`,
		}, {
			description: "generated column",
			dict: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "net"}},
				Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
				Dimensions: []string{"SrcNetPrefix"},
			},
			expected: `custom dictionary test cannot match column "SrcNetPrefix"`,
		}, {
			description: "existing column name",
			dict: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "addr"}},
				Attributes: []schema.CustomDictAttribute{{Name: "speed", Type: "UInt32"}},
				Dimensions: []string{"InIf", "OutIf"},
			},
			expected: `custom dictionary test cannot use column name "InIfSpeed"`,
		}, {
			description: "array column",
			dict: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "path"}},
				Attributes: []schema.CustomDictAttribute{{Name: "role", Type: "String"}},
				Dimensions: []string{"DstASPath"},
			},
			expected: `custom dictionary test cannot match column "DstASPath"`,
		}, {
			description: "columns of different types",
			dict: schema.CustomDict{
				Keys:       []schema.CustomDictKey{{Name: "key"}},
				Attributes: []schema.CustomDictAttribute{{Name: "kind", Type: "String"}},
				Dimensions: []string{"SrcAddr", "ExporterName"},
			},
			expected: `custom dictionary test cannot match columns of different types with key "key"`,
		},
	} {
		t.Run(tc.description, func(t *testing.T) {
			config := schema.DefaultConfiguration()
			config.CustomDictionaries = map[string]schema.CustomDict{"test": tc.dict}
			_, err := schema.New(config)
			if err == nil {
				t.Fatal("New() did not error")
			}
			if diff := helpers.Diff(err.Error(), tc.expected); diff != "" {
				t.Fatalf("New() error (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestCustomDictKeyKinds(t *testing.T) {
	attributes := []schema.CustomDictAttribute{{Name: "role", Type: "String"}}
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = map[string]schema.CustomDict{
		"addrs": {
			Keys:       []schema.CustomDictKey{{Name: "net"}},
			Attributes: attributes,
			Dimensions: []string{"SrcAddr", "DstAddr"},
		},
		"names": {
			Keys:       []schema.CustomDictKey{{Name: "name"}},
			Attributes: attributes,
			Dimensions: []string{"ExporterName"},
		},
		"ports": {
			Keys:       []schema.CustomDictKey{{Name: "port"}},
			Attributes: attributes,
			Dimensions: []string{"SrcPort", "DstPort"},
		},
		"boundaries": {
			Keys:       []schema.CustomDictKey{{Name: "boundary"}},
			Attributes: attributes,
			Dimensions: []string{"InIfBoundary"},
		},
		"interfaces": {
			Keys: []schema.CustomDictKey{
				{Name: "exporter", MatchDimension: "ExporterAddress"},
				{Name: "interface", MatchDimensionSuffix: "Name"},
			},
			Attributes: []schema.CustomDictAttribute{{Name: "information", Type: "String"}},
			Dimensions: []string{"InIf", "OutIf"},
		},
	}
	s, err := schema.New(config)
	if err != nil {
		t.Fatalf("New() error:\n%+v", err)
	}
	got := map[string][]schema.ValueKind{}
	for name := range config.CustomDictionaries {
		got[name] = s.CustomDictKeyKinds(name)
	}
	expected := map[string][]schema.ValueKind{
		"addrs":      {schema.ValueIP},
		"names":      {schema.ValueString},
		"ports":      {schema.ValueUint},
		"boundaries": {schema.ValueString},
		"interfaces": {schema.ValueIP, schema.ValueString},
	}
	if diff := helpers.Diff(got, expected); diff != "" {
		t.Fatalf("CustomDictKeyKinds() (-got, +want):\n%s", diff)
	}
}

// We need MatchDimension or MatchDimensionSuffix for multiple keys
func TestCustomDictMultiKeyErr(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{
			{Name: "exporter"},
			{Name: "interface"},
		},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "string", Label: "DimensionAttribute"},
		},
		Source:     "test.csv",
		Dimensions: []string{"OutIf", "InIf"},
	}

	_, err := schema.New(config)
	if err == nil {
		t.Fatal("New() did not error")
	}

	if diff := helpers.Diff(err.Error(), "custom dictionary test has more than one key, but key exporter has neither MatchDimension nor MatchDimensionSuffix set"); diff != "" {
		t.Fatalf("New() did not error correctly\n %s", diff)
	}
}

// A dict without key makes no sense, catch this
func TestCustomDictNoKeyErr(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.CustomDictionaries = make(map[string]schema.CustomDict)
	config.CustomDictionaries["test"] = schema.CustomDict{
		Keys: []schema.CustomDictKey{},
		Attributes: []schema.CustomDictAttribute{
			{Name: "csv_col_name", Type: "string", Label: "DimensionAttribute"},
		},
		Source:     "test.csv",
		Dimensions: []string{"OutIf", "InIf"},
	}

	_, err := schema.New(config)
	if err == nil {
		t.Fatal("New() did not error")
	}

	if diff := helpers.Diff(err.Error(), "custom dictionary test has no keys, this is not supported"); diff != "" {
		t.Fatalf("New() did not error correctly\n %s", diff)
	}
}

func TestSkipIndexTypeValidation(t *testing.T) {
	for _, tc := range []struct {
		idxType string
		wantCH  string
		wantErr bool
	}{
		{"minmax", "minmax", false},
		{"set(0)", "set(0)", false},
		{"set(10)", "set(10)", false},
		{"bloom(0.001)", "bloom_filter(0.001)", false},
		{"bloom(0.5)", "bloom_filter(0.5)", false},
		{"bloom(0.999)", "bloom_filter(0.999)", false},
		{"bloom(0)", "", true},
		{"bloom(1)", "", true},
		{"bloom(1.5)", "", true},
		{"set(-1)", "", true},
		{"set(abc)", "", true},
		{"unknown", "", true},
	} {
		var s schema.SkipIndexType
		err := s.UnmarshalText([]byte(tc.idxType))
		if tc.wantErr {
			if err == nil {
				t.Errorf("SkipIndexType(%q): expected error, got none", tc.idxType)
			}
		} else {
			if err != nil {
				t.Errorf("SkipIndexType(%q): unexpected error: %v", tc.idxType, err)
			} else {
				chType, err := s.ClickHouseType()
				if err != nil {
					t.Errorf("SkipIndexType(%q): ClickHouseType error after valid UnmarshalText: %v", tc.idxType, err)
				} else if chType != tc.wantCH {
					t.Errorf("SkipIndexType(%q): got CH type %q, want %q", tc.idxType, chType, tc.wantCH)
				}
			}
		}
	}
}

func TestSkipIndexInvalidColumn(t *testing.T) {
	config := schema.DefaultConfiguration()
	config.Indexes = map[schema.ColumnKey]schema.SkipIndexType{
		schema.ColumnKey(99999): "bloom(0.001)",
	}
	if _, err := schema.New(config); err == nil {
		t.Fatal("New() did not error for unknown column")
	}
}
