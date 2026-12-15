// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package main_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	cmd "akvorado/cmd/helper"
	"akvorado/common/helpers"
)

// TestGrafanaMetrics checks that the generated dashboards only use metrics
// defined in the code.
func TestGrafanaMetrics(t *testing.T) {
	// packages.Load uses ./... which is relative to the working directory.
	t.Chdir("../..")
	root := cmd.RootCmd
	buf := new(bytes.Buffer)
	root.SetOut(buf)
	root.SetArgs([]string{"metrics", "--format", "json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("`metrics` error:\n%+v", err)
	}
	var out struct {
		Metrics []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"metrics"`
	}
	if err := json.Unmarshal(buf.Bytes(), &out); err != nil {
		t.Fatalf("Unmarshal() error:\n%+v", err)
	}
	known := []string{}
	for _, m := range out.Metrics {
		switch m.Type {
		case "histogram":
			for _, suffix := range []string{"bucket", "sum", "count"} {
				known = append(known, fmt.Sprintf("%s_%s", m.Name, suffix))
			}
		case "summary":
			for _, suffix := range []string{"sum", "count"} {
				known = append(known, fmt.Sprintf("%s_%s", m.Name, suffix))
			}
			known = append(known, m.Name)
		default:
			known = append(known, m.Name)
		}
	}

	dir := t.TempDir()
	root.SetArgs([]string{"grafana", dir})
	if err := root.Execute(); err != nil {
		t.Fatalf("`grafana` error:\n%+v", err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*.json"))
	if err != nil {
		t.Fatalf("Glob() error:\n%+v", err)
	}
	if diff := helpers.Diff(len(files), 2); diff != "" {
		t.Fatalf("`grafana` number of dashboards (-got, +want):\n%s", diff)
	}

	nameRegex := regexp.MustCompile(`__name__=~"([^"]+)"`)
	nameLiteral := regexp.MustCompile(`\bakvorado_[a-zA-Z0-9_]+`)
	checked := 0
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("ReadFile() error:\n%+v", err)
		}
		var dashboard any
		if err := json.Unmarshal(content, &dashboard); err != nil {
			t.Fatalf("Unmarshal(%q) error:\n%+v", file, err)
		}
		for _, expr := range grafanaExpressions(dashboard) {
			// A regular expression on the name should match a metric.
			for _, match := range nameRegex.FindAllStringSubmatch(expr, -1) {
				re, err := regexp.Compile(fmt.Sprintf("^(?:%s)$", match[1]))
				if err != nil {
					t.Errorf("%s: invalid regular expression %q:\n%+v", filepath.Base(file), match[1], err)
					continue
				}
				checked++
				if !slices.ContainsFunc(known, re.MatchString) {
					t.Errorf("%s: no metric matches %q", filepath.Base(file), match[1])
				}
			}
			expr = nameRegex.ReplaceAllString(expr, "")
			for _, name := range nameLiteral.FindAllString(expr, -1) {
				checked++
				if !slices.Contains(known, name) {
					t.Errorf("%s: unknown metric %q in %q", filepath.Base(file), name, expr)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no metric found in dashboards")
	}
}

// grafanaExpressions returns the PromQL and LogQL expressions found in a
// decoded dashboard.
func grafanaExpressions(v any) []string {
	var result []string
	switch v := v.(type) {
	case map[string]any:
		for key, value := range v {
			if expr, ok := value.(string); ok && key == "expr" {
				// LogQL selectors use the names of services, not metrics.
				if !strings.Contains(expr, "service_name") {
					result = append(result, expr)
				}
				continue
			}
			result = append(result, grafanaExpressions(value)...)
		}
	case []any:
		for _, value := range v {
			result = append(result, grafanaExpressions(value)...)
		}
	}
	return result
}
