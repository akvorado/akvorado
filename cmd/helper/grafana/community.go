// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/grafana/grafana-foundation-sdk/go/cog"
	"github.com/grafana/grafana-foundation-sdk/go/common"
	"github.com/grafana/grafana-foundation-sdk/go/dashboard"
	"github.com/grafana/grafana-foundation-sdk/go/logs"
	"github.com/grafana/grafana-foundation-sdk/go/loki"
	"github.com/grafana/grafana-foundation-sdk/go/timeseries"
)

// communityDashboard is a dashboard published on grafana.com.
type communityDashboard struct {
	id       int
	revision int
	path     string
	title    string
	// replacements are pairs of old and new strings, applied in order to all
	// the strings of the dashboard.
	replacements []string
	// removed lists the titles of the panels to remove.
	removed []string
	// columns maps the title of a panel to its new horizontal position and
	// width, to fill the room of removed panels.
	columns map[string][2]int
	// removedVariables lists the names of the variables to remove.
	removedVariables []string
	// removedLinks lists the titles of the links to remove.
	removedLinks []string
	// links are pairs of title and URL for the links to add.
	links [][2]string
	// logs is the LogQL stream selector for the logs row. No row when empty.
	logs string
}

var communityDashboards = []communityDashboard{
	{
		id:           1860,
		revision:     46,
		path:         "akvorado/node-exporter.json",
		title:        "Node Exporter",
		removedLinks: []string{"GitHub", "Grafana"},
	}, {
		id:       19724,
		revision: 1,
		path:     "akvorado/cadvisor.json",
		title:    "cAdvisor",
		replacements: []string{
			// Let Grafana choose the window of the rates.
			`[$interval]`, `[$__rate_interval]`,
			// There are no statistics for the root cgroup. Use the sum of
			// all containers.
			`id="/"}`, `job=~"$job",name=~".+"}`,
			`) by (id)`, `)`,
		},
		removedVariables: []string{"interval"},
		logs:             `{service_name=~".+", instance=~"${container:regex}"}`,
	}, {
		id:       23285,
		revision: 1,
		path:     "akvorado/clickhouse.json",
		title:    "ClickHouse",
		replacements: []string{
			// The node exporter runs on the host, not next to ClickHouse.
			`cluster="$Cluster", instance=~"$Instance:9100"`, `job="node-exporter"`,
			`cluster=~"$Cluster", device="bond0", instance =~ "$Instance:9100"`, `job="node-exporter", device!~"lo|veth.*|br-.*|docker.*"`,
			// Alloy removes the port from the instance.
			`$instance:9363`, `$Instance`,
			`$Instance:9363`, `$Instance`,
			`/^(.*):9363$/`, ``,
			// Recent versions of ClickHouse put the name of the disk in a label.
			`ClickHouseAsyncMetrics_DiskAvailable_.*"`, `ClickHouseAsyncMetrics_DiskAvailable"`,
			`ClickHouseAsyncMetrics_DiskTotal_.*"`, `ClickHouseAsyncMetrics_DiskTotal"`,
			`ClickHouseAsyncMetrics_DiskUnreserved_.*"`, `ClickHouseAsyncMetrics_DiskUnreserved"`,
			`ClickHouseAsyncMetrics_DiskUsed_.*"`, `ClickHouseAsyncMetrics_DiskUsed"`,
			// There is no cluster label. The job is the closest one.
			`cluster="$`, `job="$`,
			`, cluster)`, `, job)`,
		},
		removedLinks: []string{"ClickHouse monitoring docs"},
		logs:         `{service_name=~"clickhouse.*"}`,
	}, {
		id:       25462,
		revision: 1,
		path:     "akvorado/kafka.json",
		title:    "Kafka",
		replacements: []string{
			// The Kafka exporter of Alloy uses another name for the lag.
			`kafka_consumergroup_lag{`, `kafka_consumergroup_uncommitted_offsets{`,
		},
		// These panels need a metric only provided by another exporter.
		removed: []string{
			"Partitions Without Active Consumer",
			"Active Consumers by Topic / Partition",
		},
		columns: map[string][2]int{
			"Brokers":                {0, 6},
			"Topics":                 {6, 6},
			"Partitions":             {12, 6},
			"Consumer Groups":        {18, 6},
			"Partitions per Topic":   {0, 12},
			"Consumer Group Members": {12, 12},
		},
		removedLinks: []string{"kafka-exporter on GitHub"},
		links:        [][2]string{{"Kafka UI", "../kafka-ui"}},
		logs:         `{service_name="kafka"}`,
	},
}

// FetchCommunity fetches the community dashboards and adapts them to the Docker
// Compose setup.
func FetchCommunity(ctx context.Context, client *http.Client) ([]Dashboard, error) {
	var dashboards []Dashboard
	for _, c := range communityDashboards {
		url := fmt.Sprintf("https://grafana.com/api/dashboards/%d/revisions/%d/download", c.id, c.revision)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, fmt.Errorf("unable to build request for dashboard %d: %w", c.id, err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("unable to fetch dashboard %d: %w", c.id, err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("unable to read dashboard %d: %w", c.id, err)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("unable to fetch dashboard %d: %s", c.id, resp.Status)
		}
		content, err := c.patch(raw)
		if err != nil {
			return nil, fmt.Errorf("unable to patch dashboard %d: %w", c.id, err)
		}
		dashboards = append(dashboards, Dashboard{Path: c.path, Content: content})
	}
	return dashboards, nil
}

// patch adapts a community dashboard to the Docker Compose setup.
func (c communityDashboard) patch(raw []byte) ([]byte, error) {
	var d map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	// Keep numbers as they are written.
	decoder.UseNumber()
	if err := decoder.Decode(&d); err != nil {
		return nil, fmt.Errorf("unable to decode: %w", err)
	}

	// These keys are only for the import dialog of Grafana.
	for _, key := range []string{"__inputs", "__requires", "__elements", "id"} {
		delete(d, key)
	}
	d["gnetId"] = c.id
	d["revision"] = c.revision
	d["title"] = c.title
	d["tags"] = []any{tag}

	replacer := strings.NewReplacer(append(
		[]string{"${DS_PROMETHEUS}", fmt.Sprintf("${%s}", promVariable)},
		c.replacements...)...)
	replaceStrings(d, replacer)

	templating, _ := d["templating"].(map[string]any)
	if templating == nil {
		templating = map[string]any{}
		d["templating"] = templating
	}
	variables, _ := templating["list"].([]any)
	hasProm := slices.ContainsFunc(variables, func(v any) bool {
		variable, _ := v.(map[string]any)
		// The references to this name are already replaced.
		if variable["name"] == "DS_PROMETHEUS" {
			variable["name"] = promVariable
		}
		return variable["type"] == "datasource" && variable["query"] == "prometheus"
	})
	if !hasProm {
		variable, err := toMap(dashboard.NewDatasourceVariableBuilder(promVariable).
			Label(promLabel).
			Type("prometheus"))
		if err != nil {
			return nil, err
		}
		variables = append([]any{variable}, variables...)
	}

	variables = slices.DeleteFunc(variables, func(v any) bool {
		variable, _ := v.(map[string]any)
		name, _ := variable["name"].(string)
		return slices.Contains(c.removedVariables, name)
	})

	// Use the same labels on all dashboards.
	for _, v := range variables {
		variable, _ := v.(map[string]any)
		label, _ := variable["label"].(string)
		if label == "" {
			continue
		}
		if variable["type"] == "datasource" {
			label = strings.ReplaceAll(label, "DataSource", promLabel)
		}
		variable["label"] = fmt.Sprintf("%s%s", strings.ToUpper(label[:1]), label[1:])
	}

	// Make the other dashboards reachable.
	links, _ := d["links"].([]any)
	links = slices.DeleteFunc(links, func(l any) bool {
		link, _ := l.(map[string]any)
		title, _ := link["title"].(string)
		url, _ := link["url"].(string)
		// Some links are templates to fill by hand.
		return slices.Contains(c.removedLinks, title) || strings.Contains(url, "{{")
	})
	builders := []*dashboard.DashboardLinkBuilder{
		dashboard.NewDashboardLinkBuilder("Dashboards").
			Type(dashboard.DashboardLinkTypeDashboards).
			Tags([]string{tag}).
			AsDropdown(true).
			KeepTime(true),
	}
	for _, l := range c.links {
		builders = append(builders, dashboard.NewDashboardLinkBuilder(l[0]).
			Type(dashboard.DashboardLinkTypeLink).
			Url(l[1]).
			Icon("external link").
			TargetBlank(true))
	}
	for _, builder := range builders {
		link, err := toMap(builder)
		if err != nil {
			return nil, err
		}
		// The SDK puts links in the controls menu by default.
		delete(link, "placement")
		links = append(links, link)
	}
	d["links"] = links

	panels, _ := d["panels"].([]any)
	panels = c.arrange(panels)
	d["panels"] = panels

	if c.logs != "" {
		variable, err := toMap(dashboard.NewDatasourceVariableBuilder(lokiVariable).
			Label("Loki").
			Type("loki"))
		if err != nil {
			return nil, err
		}
		variables = append(variables, variable)

		// Put the row after the last panel.
		var maxID, bottom int64
		for _, p := range panels {
			panel, _ := p.(map[string]any)
			maxID = max(maxID, panelMaxID(panel))
			gridPos, _ := panel["gridPos"].(map[string]any)
			bottom = max(bottom, toInt(gridPos["y"])+toInt(gridPos["h"]))
		}
		var logPanelMaps []any
		for i, builder := range classicLogPanels(c.logs) {
			panel, err := toMap(builder)
			if err != nil {
				return nil, err
			}
			panel["id"] = maxID + 2 + int64(i)
			logPanelMaps = append(logPanelMaps, panel)
		}
		d["panels"] = append(panels, map[string]any{
			"type":      "row",
			"title":     "Logs",
			"collapsed": true,
			"id":        maxID + 1,
			"gridPos":   map[string]any{"x": 0, "y": bottom, "w": 24, "h": 1},
			"panels":    logPanelMaps,
		})
	}
	templating["list"] = variables

	return encode(d)
}

// arrange removes and moves panels, including the ones inside rows.
func (c communityDashboard) arrange(panels []any) []any {
	panels = slices.DeleteFunc(panels, func(p any) bool {
		panel, _ := p.(map[string]any)
		title, _ := panel["title"].(string)
		return slices.Contains(c.removed, title)
	})
	for _, p := range panels {
		panel, _ := p.(map[string]any)
		title, _ := panel["title"].(string)
		gridPos, _ := panel["gridPos"].(map[string]any)
		if column, ok := c.columns[title]; ok && gridPos != nil {
			gridPos["x"] = column[0]
			gridPos["w"] = column[1]
		}
		if nested, ok := panel["panels"].([]any); ok {
			panel["panels"] = c.arrange(nested)
		}
	}
	return panels
}

// classicLogPanels is logPanels for the classic dashboard format, used by the
// community dashboards.
func classicLogPanels(selector string) []cog.Builder[dashboard.Panel] {
	ref := common.DataSourceRef{
		Type: new("loki"),
		Uid:  new(fmt.Sprintf("${%s}", lokiVariable)),
	}
	return []cog.Builder[dashboard.Panel]{
		timeseries.NewPanelBuilder().
			Title("Log volume").
			Datasource(ref).
			Unit("short").
			Min(0).
			Span(gridWidth).
			Height(5).
			DrawStyle(common.GraphDrawStyleBars).
			FillOpacity(60).
			LineWidth(0).
			Stacking(common.NewStackingConfigBuilder().Mode(common.StackingModeNormal)).
			Tooltip(common.NewVizTooltipOptionsBuilder().
				Mode(common.TooltipDisplayModeMulti).
				Sort(common.SortOrderNone)).
			WithTarget(loki.NewDataqueryBuilder().
				Expr(logVolumeQuery(selector)).
				LegendFormat("{{level}}").
				RefId("A")),
		logs.NewPanelBuilder().
			Title("Logs").
			Datasource(ref).
			Span(gridWidth).
			Height(12).
			ShowTime(true).
			WrapLogMessage(true).
			EnableLogDetails(true).
			SortOrder(common.LogsSortOrderDescending).
			WithTarget(loki.NewDataqueryBuilder().
				Expr(logLinesQuery(selector, false)).
				MaxLines(logMaxLines).
				RefId("A")),
	}
}

// replaceStrings applies a replacer to all the strings of a decoded JSON value.
func replaceStrings(v any, replacer *strings.Replacer) any {
	switch v := v.(type) {
	case string:
		return replacer.Replace(v)
	case map[string]any:
		for key, value := range v {
			v[key] = replaceStrings(value, replacer)
		}
	case []any:
		for i, value := range v {
			v[i] = replaceStrings(value, replacer)
		}
	}
	return v
}

// panelMaxID returns the greatest ID of a panel and the panels it contains.
func panelMaxID(panel map[string]any) int64 {
	result := toInt(panel["id"])
	nested, _ := panel["panels"].([]any)
	for _, p := range nested {
		if p, ok := p.(map[string]any); ok {
			result = max(result, panelMaxID(p))
		}
	}
	return result
}

func toInt(v any) int64 {
	number, ok := v.(json.Number)
	if !ok {
		return 0
	}
	result, _ := number.Int64()
	return result
}

// toMap builds an object with the SDK and converts it to a decoded JSON value.
func toMap[T any](builder interface{ Build() (T, error) }) (map[string]any, error) {
	built, err := builder.Build()
	if err != nil {
		return nil, fmt.Errorf("unable to build: %w", err)
	}
	raw, err := json.Marshal(built)
	if err != nil {
		return nil, fmt.Errorf("unable to encode: %w", err)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("unable to decode: %w", err)
	}
	return result, nil
}
