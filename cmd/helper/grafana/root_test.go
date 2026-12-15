// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"akvorado/cmd/helper/metrics"
	"akvorado/common/helpers"
)

// checkFixture compares JSON content with the content of a file.
func checkFixture(t *testing.T, got []byte, path string) {
	t.Helper()
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error:\n%+v", err)
	}
	var gotJSON, wantJSON any
	if err := json.Unmarshal(got, &gotJSON); err != nil {
		t.Fatalf("Unmarshal() error:\n%+v", err)
	}
	if err := json.Unmarshal(want, &wantJSON); err != nil {
		t.Fatalf("Unmarshal(%q) error:\n%+v", path, err)
	}
	if diff := helpers.Diff(gotJSON, wantJSON); diff != "" {
		f, err := os.CreateTemp("", fmt.Sprintf("grafana-*-%s", filepath.Base(path)))
		if err != nil {
			t.Fatalf("CreateTemp() error:\n%+v", err)
		}
		defer f.Close()
		if _, err := f.Write(got); err != nil {
			t.Fatalf("Write() error:\n%+v", err)
		}
		t.Errorf("%s (-got, +want):\n%s\nCheck %s for the current content", path, diff, f.Name())
	}
}

func TestGenerate(t *testing.T) {
	info := []metrics.Info{
		{Name: "akvorado_cmd_uptime_seconds", Type: "gauge"},
		{Name: "akvorado_demoexporter_flows_sent_packets_total", Type: "counter"},
		{
			Name:   "akvorado_inlet_flow_input_udp_bytes_total",
			Type:   "counter",
			Labels: []string{"listener", "worker", "exporter"},
		},
		{
			Name:   "akvorado_inlet_flow_input_udp_size_bytes",
			Type:   "summary",
			Labels: []string{"listener", "worker", "exporter"},
		},
		{
			Name:   "akvorado_inlet_kafka_errors_total",
			Type:   "counter",
			Labels: []string{"error"},
		},
		{Name: "akvorado_outlet_clickhouse_insert_time_seconds", Type: "histogram"},
		{Name: "akvorado_outlet_kafkainput_workers", Type: "gauge"},
	}
	dashboards, err := Generate(info)
	if err != nil {
		t.Fatalf("Generate() error:\n%+v", err)
	}
	fixtures := map[string]string{
		"akvorado/akvorado.json":        filepath.Join("testdata", "akvorado-expected.json"),
		"akvorado/troubleshooting.json": filepath.Join("..", "..", "..", "docker", "grafana", "dashboards", "akvorado", "troubleshooting.json"),
	}
	if diff := helpers.Diff(len(dashboards), len(fixtures)); diff != "" {
		t.Fatalf("Generate() number of dashboards (-got, +want):\n%s", diff)
	}
	for _, d := range dashboards {
		fixture, ok := fixtures[d.Path]
		if !ok {
			t.Errorf("Generate() unexpected dashboard %q", d.Path)
			continue
		}
		checkFixture(t, d.Content, fixture)
	}
}

func TestCommunityPatch(t *testing.T) {
	c := communityDashboard{
		id:               12,
		revision:         3,
		title:            "ClickHouse",
		replacements:     []string{`cluster="$Cluster"`, `job="$Cluster"`},
		removed:          []string{"Unsupported"},
		removedLinks:     []string{"Upstream"},
		removedVariables: []string{"interval"},
		links:            [][2]string{{"UI", "../ui"}},
		columns:          map[string][2]int{"Queries": {4, 20}},
		logs:             `{service_name="clickhouse"}`,
	}
	input, err := os.ReadFile(filepath.Join("testdata", "community-input.json"))
	if err != nil {
		t.Fatalf("ReadFile() error:\n%+v", err)
	}
	got, err := c.patch(input)
	if err != nil {
		t.Fatalf("patch() error:\n%+v", err)
	}
	checkFixture(t, got, filepath.Join("testdata", "community-expected.json"))
}
