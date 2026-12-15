// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

// Package grafana generates the Grafana dashboards shipped with the Docker
// Compose setup. It also fetches and patches some community dashboards.
package grafana

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/grafana/grafana-foundation-sdk/go/cog"
	"github.com/grafana/grafana-foundation-sdk/go/common"
	"github.com/grafana/grafana-foundation-sdk/go/dashboardv2"
	"github.com/grafana/grafana-foundation-sdk/go/logs"
	"github.com/grafana/grafana-foundation-sdk/go/loki"
	"github.com/grafana/grafana-foundation-sdk/go/prometheus"
	"github.com/grafana/grafana-foundation-sdk/go/stat"
	"github.com/grafana/grafana-foundation-sdk/go/statetimeline"
	"github.com/grafana/grafana-foundation-sdk/go/timeseries"
)

const (
	// tag is set on all dashboards. The dashboard links use it.
	tag = "akvorado"
	// promVariable and lokiVariable are the names of the data source variables.
	promVariable = "datasource"
	lokiVariable = "loki"
	// promLabel is the label of the Prometheus data source variable.
	promLabel = "Datasource"
	// akvoradoServices matches the log streams of the Akvorado services.
	akvoradoServices = `service_name=~"akvorado-(inlet|outlet|orchestrator|console)"`
	// gridWidth is the number of columns of the grid of a dashboard.
	gridWidth = 24
	// logMaxLines is the maximum number of lines for a log panel.
	logMaxLines = 500
)

// lokiIndexedLabels are the labels of the log lines that are not structured
// metadata.
var lokiIndexedLabels = []string{"instance", "level", "detected_level", "module", "service_name"}

// Dashboard is a dashboard to write to a file.
type Dashboard struct {
	// Path is relative to the dashboard directory.
	Path    string
	Content []byte
}

// board is a dashboard made of rows of panels.
type board struct {
	uid     string
	builder *dashboardv2.DashboardBuilder
	rows    *dashboardv2.RowsBuilder
	panels  int
	err     error // first error met when adding rows
}

// panel is a panel with its size on the grid.
type panel struct {
	builder *dashboardv2.PanelBuilder
	width   int64
	height  int64
}

// target is a query with the format of its legend.
type target struct {
	expr   string
	legend string
}

func newBoard(uid, title, description string) *board {
	return &board{
		uid: uid,
		builder: dashboardv2.NewDashboardBuilder(title).
			Description(description).
			Tags([]string{tag}).
			CursorSync(dashboardv2.DashboardCursorSyncCrosshair).
			TimeSettings(dashboardv2.NewTimeSettingsBuilder().
				From("now-3h").
				To("now").
				AutoRefresh("1m").
				Timezone(common.TimeZoneBrowser)).
			DatasourceVariable(dashboardv2.NewDatasourceVariableBuilder(promVariable).
				Label(promLabel).
				PluginId("prometheus")).
			DatasourceVariable(dashboardv2.NewDatasourceVariableBuilder(lokiVariable).
				Label("Loki").
				PluginId("loki")),
		rows: dashboardv2.Rows(),
	}
}

// addPanel adds a panel to a dashboard and returns its key.
func (b *board) addPanel(p *panel) string {
	b.panels++
	key := fmt.Sprintf("panel-%d", b.panels)
	b.builder.Panel(key, p.builder.Id(float64(b.panels)))
	return key
}

// addRow adds a row and its panels to a dashboard.
func (b *board) addRow(title string, collapsed bool, panels ...*panel) {
	grid := dashboardv2.Grid()
	var x, y, height int64
	for _, p := range panels {
		// Go to the next line when the panel does not fit.
		if x+p.width > gridWidth {
			x = 0
			y += height
			height = 0
		}
		grid.Item(dashboardv2.GridItem(b.addPanel(p)).X(x).Y(y).Width(p.width).Height(p.height))
		x += p.width
		height = max(height, p.height)
	}
	b.rows.Row(dashboardv2.Row(title).Collapse(collapsed).GridLayout(grid))
}

// addSparseRow adds a collapsed row where panels without data are hidden. The
// size of the panels is not used.
func (b *board) addSparseRow(title string, panels ...*panel) {
	withData, err := dashboardv2.NewConditionalRenderingDataBuilder().Value(true).Build()
	if err != nil {
		b.err = fmt.Errorf("unable to build condition for row %q: %w", title, err)
		return
	}
	grid := dashboardv2.AutoGrid().MaxColumnCount(gridWidth / 8)
	for _, p := range panels {
		grid.Item(dashboardv2.AutoGridItem(b.addPanel(p)).
			ConditionalRendering(dashboardv2.NewConditionalRenderingGroupBuilder().
				Visibility(dashboardv2.ConditionalRenderingGroupSpecVisibilityShow).
				Condition(dashboardv2.ConditionalRenderingGroupSpecConditionAnd).
				Item(dashboardv2.ConditionalRenderingVariableKindOrConditionalRenderingDataKindOrConditionalRenderingTimeRangeSizeKind{
					ConditionalRenderingDataKind: &withData,
				})))
	}
	b.rows.Row(dashboardv2.Row(title).Collapse(true).AutoGridLayout(grid))
}

// render encodes a dashboard to JSON.
func (b *board) render(links ...cog.Builder[dashboardv2.DashboardLink]) ([]byte, error) {
	if b.err != nil {
		return nil, b.err
	}
	// A dropdown listing the other dashboards
	links = append([]cog.Builder[dashboardv2.DashboardLink]{
		dashboardv2.NewDashboardLinkBuilder().
			Title("Dashboards").
			Type(dashboardv2.DashboardLinkTypeDashboards).
			Tags([]string{tag}).
			AsDropdown(true).
			KeepTime(true),
	}, links...)
	// The name of the manifest is the UID of the dashboard.
	manifest, err := dashboardv2.Manifest(b.uid, b.builder.Links(links).RowsLayout(b.rows)).Build()
	if err != nil {
		return nil, fmt.Errorf("unable to build dashboard %q: %w", b.uid, err)
	}
	return encode(manifest)
}

func datasource(variable string) *dashboardv2.Dashboardv2DataQueryKindDatasourceBuilder {
	return dashboardv2.NewDashboardv2DataQueryKindDatasourceBuilder().
		Name(fmt.Sprintf("${%s}", variable))
}

// newPanel returns a panel of the default size.
func newPanel(title, description string, viz cog.Builder[dashboardv2.VizConfigKind], queries ...cog.Builder[dashboardv2.DataQueryKind]) *panel {
	data := dashboardv2.NewQueryGroupBuilder()
	for i, query := range queries {
		data.Target(dashboardv2.NewTargetBuilder().
			Query(query).
			RefId(string(rune('A' + i))))
	}
	return &panel{
		builder: dashboardv2.NewPanelBuilder().
			Title(title).
			Description(description).
			Visualization(viz).
			Data(data),
		width:  8,
		height: 7,
	}
}

// size sets the size of a panel on the grid.
func (p *panel) size(width, height int64) *panel {
	p.width = width
	p.height = height
	return p
}

func promQueries(targets ...target) []cog.Builder[dashboardv2.DataQueryKind] {
	var queries []cog.Builder[dashboardv2.DataQueryKind]
	for _, t := range targets {
		queries = append(queries, prometheus.NewQueryV2Builder().
			Datasource(datasource(promVariable)).
			Expr(t.expr).
			LegendFormat(t.legend))
	}
	return queries
}

func timeseriesViz(unit string, targets ...target) *timeseries.VisualizationV2Builder {
	legend := common.NewVizLegendOptionsBuilder().
		ShowLegend(true).
		Placement(common.LegendPlacementBottom).
		DisplayMode(common.LegendDisplayModeList)
	for _, t := range targets {
		// With one series per label value, a table is easier to read.
		if strings.Contains(t.legend, "{{") {
			legend.DisplayMode(common.LegendDisplayModeTable).
				Calcs([]string{"mean", "max"}).
				SortBy("Max").
				SortDesc(true)
		}
	}
	return timeseries.NewVisualizationV2Builder().
		Unit(unit).
		Min(0).
		LineWidth(1).
		FillOpacity(10).
		ShowPoints(common.VisibilityModeNever).
		Legend(legend).
		Tooltip(common.NewVizTooltipOptionsBuilder().
			Mode(common.TooltipDisplayModeMulti).
			Sort(common.SortOrderDescending))
}

func timeseriesPanel(title, description, unit string, targets ...target) *panel {
	return newPanel(title, description, timeseriesViz(unit, targets...), promQueries(targets...)...)
}

// threshold returns a threshold step. The first step of a list has no value.
func threshold(color string, value ...float64) dashboardv2.Threshold {
	step := dashboardv2.Threshold{Color: color}
	if len(value) > 0 {
		step.Value = &value[0]
	}
	return step
}

func statViz(unit string, steps ...dashboardv2.Threshold) *stat.VisualizationV2Builder {
	return stat.NewVisualizationV2Builder().
		Unit(unit).
		ColorMode(common.BigValueColorModeValue).
		GraphMode(common.BigValueGraphModeArea).
		Orientation(common.VizOrientationAuto).
		ReduceOptions(common.NewReduceDataOptionsBuilder().
			Calcs([]string{"lastNotNull"}).
			Fields("").
			Values(false)).
		Thresholds(dashboardv2.NewThresholdsConfigBuilder().
			Mode(dashboardv2.ThresholdsModeAbsolute).
			Steps(steps))
}

func statPanel(title, description, unit, expr string, steps ...dashboardv2.Threshold) *panel {
	return newPanel(title, description, statViz(unit, steps...),
		promQueries(target{expr, "__auto"})...).size(4, 4)
}

// servicesPanel returns a panel with the status of each service over time.
func servicesPanel() *panel {
	up := "Up"
	down := "Down"
	green := "green"
	red := "red"
	return newPanel("Services",
		"Status of the Akvorado services and of the services they depend on, as seen by Prometheus.",
		statetimeline.NewVisualizationV2Builder().
			ShowValue(common.VisibilityModeAuto).
			RowHeight(0.8).
			MergeValues(true).
			FillOpacity(80).
			LineWidth(0).
			Legend(common.NewVizLegendOptionsBuilder().ShowLegend(false)).
			Tooltip(common.NewVizTooltipOptionsBuilder().
				Mode(common.TooltipDisplayModeSingle).
				Sort(common.SortOrderNone)).
			Thresholds(dashboardv2.NewThresholdsConfigBuilder().
				Mode(dashboardv2.ThresholdsModeAbsolute).
				Steps([]dashboardv2.Threshold{threshold("red"), threshold("green", 1)})).
			// Do not rely on the color alone.
			Mappings([]dashboardv2.ValueMapping{{
				ValueMap: &dashboardv2.ValueMap{
					Type: dashboardv2.MappingTypeValue,
					Options: map[string]dashboardv2.ValueMappingResult{
						"0": {Text: &down, Color: &red},
						"1": {Text: &up, Color: &green},
					},
				},
			}}),
		promQueries(target{
			`label_replace(min by (job) (up{job=~"akvorado-(inlet|outlet|orchestrator|console)|kafka|clickhouse.*|redis|traefik"}), "service", "$1", "job", "(?:akvorado-)?(.+)")`,
			"{{service}}",
		})...)
}

// logPanels returns a panel with the volume of logs and a panel with the logs
// for the provided LogQL stream selector.
func logPanels(selector string) []*panel {
	volume := newPanel("Log volume", "Number of log lines by level.",
		timeseries.NewVisualizationV2Builder().
			Unit("short").
			Min(0).
			DrawStyle(common.GraphDrawStyleBars).
			FillOpacity(60).
			LineWidth(0).
			Stacking(common.NewStackingConfigBuilder().Mode(common.StackingModeNormal)).
			Tooltip(common.NewVizTooltipOptionsBuilder().
				Mode(common.TooltipDisplayModeMulti).
				Sort(common.SortOrderNone)).
			Legend(common.NewVizLegendOptionsBuilder().
				ShowLegend(true).
				Placement(common.LegendPlacementBottom).
				DisplayMode(common.LegendDisplayModeList)),
		loki.NewQueryV2Builder().
			Datasource(datasource(lokiVariable)).
			Expr(logVolumeQuery(selector)).
			LegendFormat("{{level}}"))
	lines := newPanel("Logs", "",
		logs.NewVisualizationV2Builder().
			ShowTime(true).
			WrapLogMessage(true).
			EnableLogDetails(true).
			SortOrder(common.LogsSortOrderDescending).
			DedupStrategy(common.LogsDedupStrategyNone),
		loki.NewQueryV2Builder().
			Datasource(datasource(lokiVariable)).
			Expr(logLinesQuery(selector, true)).
			MaxLines(logMaxLines))
	return []*panel{volume.size(gridWidth, 5), lines.size(gridWidth, 12)}
}

func logVolumeQuery(selector string) string {
	return fmt.Sprintf(`sum by (level) (count_over_time(%s[$__auto]))`, selector)
}

func logLinesQuery(selector string, metadata bool) string {
	fields := ""
	if metadata {
		// Add the structured metadata as key=value after the message. Values
		// with spaces are quoted.
		indexed := make([]string, len(lokiIndexedLabels))
		for i, label := range lokiIndexedLabels {
			indexed[i] = fmt.Sprintf(`(eq $k \"%s\")`, label)
		}
		fields = fmt.Sprintf(
			`{{range $k, $v := .}}{{if not (or %s)}} {{$k}}={{if contains \" \" $v}}{{printf \"%%q\" $v}}{{else}}{{$v}}{{end}}{{end}}{{end}}`,
			strings.Join(indexed, " "))
	}
	// The service is not part of the message.
	return fmt.Sprintf(`%s | line_format "[{{.service_name}}] {{__line__}}%s"`, selector, fields)
}

// encode encodes a value to indented JSON.
func encode(v any) ([]byte, error) {
	buf := new(bytes.Buffer)
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("unable to encode dashboard: %w", err)
	}
	return buf.Bytes(), nil
}
