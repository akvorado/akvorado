// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"fmt"

	"github.com/grafana/grafana-foundation-sdk/go/canvas"
	"github.com/grafana/grafana-foundation-sdk/go/cog"
	"github.com/grafana/grafana-foundation-sdk/go/common"
	"github.com/grafana/grafana-foundation-sdk/go/dashboardv2"
)

// diagramValue is a value displayed on the diagram.
type diagramValue struct {
	caption string
	unit    string
	expr    string
}

// diagramNode is a component of the diagram.
type diagramNode struct {
	title string
	// up is a query returning 1 when the component is up. It may be empty.
	up string
	// value is displayed inside the box.
	value diagramValue
	// flow is displayed on the arrow going to the next node.
	flow diagramValue
}

// diagramNodes are the components a flow goes through, in order.
var diagramNodes = []diagramNode{
	{
		title: "Exporters",
		value: diagramValue{
			caption: "sending flows",
			unit:    "short",
			expr:    `count(sum by (exporter) (rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval])) > 0) or vector(0)`,
		},
		flow: diagramValue{
			unit: "pps",
			expr: `sum(rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval])) or vector(0)`,
		},
	}, {
		title: "Inlet",
		up:    `min(up{job="akvorado-inlet"})`,
		value: diagramValue{
			caption: "dropped packets",
			unit:    "pps",
			expr:    `sum(rate(akvorado_inlet_flow_input_udp_in_dropped_packets_total[$__rate_interval])) or vector(0)`,
		},
		flow: diagramValue{
			unit: "ops",
			expr: `sum(rate(akvorado_inlet_kafka_sent_messages_total[$__rate_interval])) or vector(0)`,
		},
	}, {
		title: "Kafka",
		up:    `min(up{job="kafka"})`,
		value: diagramValue{
			caption: "consumer lag",
			unit:    "short",
			expr:    `max(akvorado_outlet_kafkainput_consumergroup_lag_messages) or vector(0)`,
		},
		flow: diagramValue{
			unit: "ops",
			expr: `sum(rate(akvorado_outlet_kafkainput_received_messages_total[$__rate_interval])) or vector(0)`,
		},
	}, {
		title: "Outlet",
		up:    `min(up{job="akvorado-outlet"})`,
		value: diagramValue{
			caption: "flows with errors",
			unit:    "ops",
			expr:    `sum(rate(akvorado_outlet_core_flows_errors_total[$__rate_interval])) or vector(0)`,
		},
		flow: diagramValue{
			unit: "ops",
			expr: `sum(rate(akvorado_outlet_clickhouse_flow_per_batch_sum[$__rate_interval])) or vector(0)`,
		},
	}, {
		title: "ClickHouse",
		up:    `min(up{job=~"clickhouse.*"})`,
		value: diagramValue{
			caption: "insert time (p99)",
			unit:    "s",
			expr:    `histogram_quantile(0.99, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`,
		},
	},
}

// Positions on the diagram are percentages of the size of the panel.
const (
	diagramBoxWidth  = 12.0
	diagramBoxStep   = 21.5
	diagramBoxMargin = 1.0
)

// diagramElement returns an element placed with distances to the borders of
// the panel.
func diagramElement(name, kind string, config map[string]any, left, right, top, bottom float64) *canvas.CanvasElementOptionsBuilder {
	return canvas.NewCanvasElementOptionsBuilder().
		Name(name).
		Type(kind).
		Config(config).
		Constraint(canvas.NewConstraintBuilder().
			Horizontal(canvas.HorizontalConstraintScale).
			Vertical(canvas.VerticalConstraintScale)).
		Placement(canvas.NewPlacementBuilder().Left(left).Right(right).Top(top).Bottom(bottom)).
		Background(canvas.NewBackgroundConfigBuilder().
			Color(common.NewColorDimensionConfigBuilder().Fixed("transparent")))
}

// diagramText returns the configuration of an element displaying a text or
// the value of a field.
func diagramText(mode common.TextDimensionMode, text string, size int, valign string) map[string]any {
	content := map[string]any{"mode": mode}
	if mode == common.TextDimensionModeField {
		content["field"] = text
		content["fixed"] = ""
	} else {
		content["fixed"] = text
	}
	return map[string]any{
		"text":   content,
		"color":  map[string]any{"fixed": "text"},
		"size":   size,
		"align":  "center",
		"valign": valign,
	}
}

// diagramPanel returns a panel with the path of a flow through the components
// and a few live values.
func diagramPanel() *panel {
	var targets []target
	var elements []cog.Builder[canvas.CanvasElementOptions]
	viz := canvas.NewVisualizationV2Builder().
		InlineEditing(false).
		ShowAdvancedTypes(false).
		PanZoom(false).
		InfinitePan(false)
	// Each query is a field named after its legend.
	addField := func(name, expr, unit string) {
		targets = append(targets, target{expr, name})
		viz.OverrideByName(name, []dashboardv2.DynamicConfigValue{{Id: "unit", Value: unit}})
	}

	for i, node := range diagramNodes {
		left := diagramBoxMargin + float64(i)*diagramBoxStep
		right := 100 - left - diagramBoxWidth

		border := common.NewColorDimensionConfigBuilder().Fixed("text")
		if node.up != "" {
			// The border is green when the component is up, red otherwise.
			name := fmt.Sprintf("%s up", node.title)
			targets = append(targets, target{node.up, name})
			viz.OverrideByName(name, []dashboardv2.DynamicConfigValue{
				{Id: "color", Value: map[string]any{"mode": "thresholds"}},
				{Id: "thresholds", Value: map[string]any{
					"mode": "absolute",
					"steps": []map[string]any{
						{"color": "red", "value": nil},
						{"color": "green", "value": 1},
					},
				}},
			})
			border.Field(name)
		}
		box := diagramElement(node.title, "rectangle",
			diagramText(common.TextDimensionModeFixed, node.title, 16, "top"),
			left, right, 12, 12).
			Border(canvas.NewLineConfigBuilder().Color(border).Width(2).Radius(0))
		if i+1 < len(diagramNodes) {
			// The arrow goes from the right side of this box to the left side
			// of the next one.
			box.Connections([]cog.Builder[canvas.CanvasConnection]{
				canvas.NewCanvasConnectionBuilder().
					Source(canvas.NewConnectionCoordinatesBuilder().X(1).Y(0)).
					Target(canvas.NewConnectionCoordinatesBuilder().X(-1).Y(0)).
					TargetName(diagramNodes[i+1].title).
					Color(common.NewColorDimensionConfigBuilder().Fixed("text")).
					Size(common.NewScaleDimensionConfigBuilder().Fixed(2).Min(1).Max(10)),
			})
		}
		elements = append(elements, box)

		name := fmt.Sprintf("%s: %s", node.title, node.value.caption)
		addField(name, node.value.expr, node.value.unit)
		elements = append(elements,
			diagramElement(fmt.Sprintf("%s value", node.title), "metric-value",
				diagramText(common.TextDimensionModeField, name, 20, "middle"),
				left, right, 36, 36),
			diagramElement(fmt.Sprintf("%s caption", node.title), "text",
				diagramText(common.TextDimensionModeFixed, node.value.caption, 11, "middle"),
				left, right, 66, 16))

		if node.flow.expr != "" {
			name := fmt.Sprintf("%s to %s", node.title, diagramNodes[i+1].title)
			addField(name, node.flow.expr, node.flow.unit)
			elements = append(elements,
				diagramElement(name, "metric-value",
					diagramText(common.TextDimensionModeField, name, 13, "bottom"),
					left+diagramBoxWidth, 100-left-diagramBoxStep, 20, 54))
		}
	}

	viz.Root(canvas.NewCanvasOptionsRootBuilder().Name("Diagram").Elements(elements))
	return newPanel("Flow path",
		"Path of a flow through the components. The border of a component is red when it is down.",
		viz, promQueries(targets...)...).size(gridWidth, 7)
}
