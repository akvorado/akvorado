// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"akvorado/cmd/helper/metrics"
	"akvorado/common/helpers"

	"github.com/itchyny/gojq"
)

// checkFixture applies the jq query from a file to JSON content and compares
// the result with the content of another file. Without a query file, the
// content is compared as is.
func checkFixture(t *testing.T, content []byte, queryPath, path string) {
	t.Helper()
	query := "."
	if queryPath != "" {
		raw, err := os.ReadFile(queryPath)
		if err != nil {
			t.Fatalf("ReadFile() error:\n%+v", err)
		}
		query = string(raw)
	}
	q, err := gojq.Parse(query)
	if err != nil {
		t.Fatalf("gojq.Parse() error:\n%+v", err)
	}
	var input, want any
	if err := json.Unmarshal(content, &input); err != nil {
		t.Fatalf("Unmarshal() error:\n%+v", err)
	}
	got, _ := q.Run(input).Next()
	if err, ok := got.(error); ok {
		t.Fatalf("gojq.Run() error:\n%+v", err)
	}
	fixture, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error:\n%+v", err)
	}
	if err := json.Unmarshal(fixture, &want); err != nil {
		t.Fatalf("Unmarshal(%q) error:\n%+v", path, err)
	}
	if diff := helpers.Diff(got, want); diff != "" {
		f, err := os.CreateTemp("", fmt.Sprintf("grafana-*-%s", filepath.Base(path)))
		if err != nil {
			t.Fatalf("CreateTemp() error:\n%+v", err)
		}
		defer f.Close()
		current, err := encode(got)
		if err != nil {
			t.Fatalf("encode() error:\n%+v", err)
		}
		if _, err := f.Write(current); err != nil {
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
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "console", "data", "docs", "12-troubleshooting.md"))
	if err != nil {
		t.Fatalf("ReadFile() error:\n%+v", err)
	}
	dashboards, err := Generate(info, doc)
	if err != nil {
		t.Fatalf("Generate() error:\n%+v", err)
	}
	fixtures := map[string]struct {
		query string
		path  string
	}{
		"akvorado/akvorado.json": {
			query: filepath.Join("testdata", "akvorado.jq"),
			path:  filepath.Join("testdata", "akvorado-expected.json"),
		},
		"akvorado/troubleshooting.json": {
			path: filepath.Join("..", "..", "..", "docker", "grafana", "dashboards", "akvorado", "troubleshooting.json"),
		},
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
		checkFixture(t, d.Content, fixture.query, fixture.path)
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
	checkFixture(t, got, filepath.Join("testdata", "community.jq"), filepath.Join("testdata", "community-expected.json"))
}

func TestTroubleshootingDashboardErrors(t *testing.T) {
	for _, tc := range []struct {
		description string
		doc         string
		err         string
	}{
		{
			description: "no comment",
			doc: `# Title
`,
			err: "no panel defined for the troubleshooting dashboard",
		}, {
			description: "unknown field",
			doc: `## Inlet

<!-- grafana
unknown: 1
-->
`,
			err: "field unknown not found",
		}, {
			description: "panels without section",
			doc: `<!-- grafana
panels:
  - type: services
-->
`,
			err: "no section for the panels",
		}, {
			description: "heading in a code block",
			doc:         "```console\n# Inlet\n```\n\n<!-- grafana\npanels:\n  - type: services\n-->\n",
			err:         "no section for the panels",
		}, {
			description: "unknown type",
			doc: `## Inlet

<!-- grafana
panels:
  - type: gauge
    title: Flows
-->
`,
			err: `section "Inlet", panel "Flows": unknown panel type "gauge"`,
		}, {
			description: "panel without query",
			doc: `## Inlet

<!-- grafana
panels:
  - title: Flows
-->
`,
			err: `section "Inlet", panel "Flows": a panel needs a title and queries`,
		},
	} {
		t.Run(tc.description, func(t *testing.T) {
			_, err := troubleshootingDashboard([]byte(tc.doc))
			if err == nil {
				t.Fatal("troubleshootingDashboard() did not return an error")
			}
			if !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("troubleshootingDashboard() error:\n%+v\nwant: %s", err, tc.err)
			}
		})
	}
}
