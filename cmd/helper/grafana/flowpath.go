// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"github.com/grafana/grafana-foundation-sdk/go/common"
	"github.com/grafana/grafana-foundation-sdk/go/dashboardv2"
	"github.com/grafana/grafana-foundation-sdk/go/stat"
)

// flowStep is a value on the path of a flow.
type flowStep struct {
	title string
	unit  string
	expr  string
	// steps are pairs of color and lowest value. The first value is not used.
	steps []flowThreshold
}

// flowThreshold is the color to use from a value.
type flowThreshold struct {
	color string
	value float64
}

// flowPresent is for values that should be at least 1.
var flowPresent = []flowThreshold{{"red", 0}, {"blue", 1}}

// flowSteps are the values a flow goes through, in order.
var flowSteps = []flowStep{
	{
		title: "Exporters",
		unit:  "short",
		expr:  `count(sum by (exporter) (rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval])) > 0) or vector(0)`,
		steps: flowPresent,
	}, {
		title: "Received packets",
		unit:  "pps",
		expr:  `sum(rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval])) or vector(0)`,
		steps: flowPresent,
	}, {
		title: "Dropped packets",
		unit:  "pps",
		expr:  `sum(rate(akvorado_inlet_flow_input_udp_in_dropped_packets_total[$__rate_interval])) or vector(0)`,
		steps: []flowThreshold{{"green", 0}, {"yellow", 0.001}, {"red", 5}},
	}, {
		title: "Sent to Kafka",
		unit:  "ops",
		expr:  `sum(rate(akvorado_inlet_kafka_sent_messages_total[$__rate_interval])) or vector(0)`,
		steps: flowPresent,
	}, {
		title: "Consumer lag",
		unit:  "s",
		// This is an estimate from the Kafka exporter.
		expr:  `max(kafka_consumer_lag_millis{consumergroup="akvorado-outlet"}) / 1000`,
		steps: []flowThreshold{{"green", 0}, {"yellow", 10}, {"red", 30}},
	}, {
		title: "Read from Kafka",
		unit:  "ops",
		expr:  `sum(rate(akvorado_outlet_kafkainput_received_messages_total[$__rate_interval])) or vector(0)`,
		steps: flowPresent,
	}, {
		title: "Flows with errors",
		unit:  "ops",
		expr:  `sum(rate(akvorado_outlet_core_flows_errors_total[$__rate_interval])) or vector(0)`,
		steps: []flowThreshold{{"green", 0}, {"red", 0.001}},
	}, {
		title: "Sent to ClickHouse",
		unit:  "ops",
		expr:  `sum(rate(akvorado_outlet_clickhouse_flow_per_batch_sum[$__rate_interval])) or vector(0)`,
		steps: flowPresent,
	}, {
		title: "Insert time (p99)",
		unit:  "s",
		expr:  `histogram_quantile(0.99, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`,
		steps: []flowThreshold{{"green", 0}, {"yellow", 0.5}, {"red", 30}},
	},
}

// flowPathPanel returns a panel with the values a flow goes through from the
// exporters to ClickHouse, each with its recent history.
func flowPathPanel() *panel {
	viz := stat.NewVisualizationV2Builder().
		// One column for each value
		Orientation(common.VizOrientationVertical).
		TextMode(common.BigValueTextModeValueAndName).
		ColorMode(common.BigValueColorModeValue).
		GraphMode(common.BigValueGraphModeArea).
		JustifyMode(common.BigValueJustifyModeCenter).
		PercentChangeColorMode(common.PercentChangeColorModeStandard).
		ReduceOptions(common.NewReduceDataOptionsBuilder().
			Calcs([]string{"lastNotNull"}).
			Fields("").
			Values(false))
	targets := make([]target, len(flowSteps))
	for i, step := range flowSteps {
		// Each query is a field named after its legend.
		targets[i] = target{step.expr, step.title}
		steps := make([]map[string]any, len(step.steps))
		for j, threshold := range step.steps {
			steps[j] = map[string]any{"color": threshold.color, "value": threshold.value}
			if j == 0 {
				steps[j]["value"] = nil
			}
		}
		viz.OverrideByName(step.title, []dashboardv2.DynamicConfigValue{
			{Id: "unit", Value: step.unit},
			{Id: "thresholds", Value: map[string]any{"mode": "absolute", "steps": steps}},
		})
	}
	return newPanel("Flow path",
		"Values on the path of a flow, from the exporters to ClickHouse.",
		viz, promQueries(targets...)...).size(gridWidth, 5)
}
