// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"fmt"
	"slices"
	"strings"

	"akvorado/cmd/helper/metrics"
)

// services lists the metric prefixes to include, in display order.
var services = []struct {
	prefix string
	title  string
}{
	{"akvorado_inlet", "Inlet"},
	{"akvorado_outlet", "Outlet"},
	{"akvorado_orchestrator", "Orchestrator"},
	{"akvorado_console", "Console"},
	{"akvorado_common", "Common"},
	{"akvorado_cmd", "Process"},
}

// sharedPrefixes are the prefixes of metrics exposed by all the services.
var sharedPrefixes = []string{"akvorado_common", "akvorado_cmd"}

// ignoredLabels are labels with too many values to get one series for each.
var ignoredLabels = []string{"index", "obs_domain_id", "oid", "template_id", "worker"}

// gaugeCounters are metrics declared as gauges but behaving as counters.
var gaugeCounters = []string{
	"akvorado_inlet_flow_input_udp_in_dropped_packets_total",
}

// spellings maps words of metric names to their spelling in titles.
var spellings = map[string]string{
	"agentid":          "agent ID",
	"bioris":           "BioRIS",
	"bmp":              "BMP",
	"clickhouse":       "ClickHouse",
	"consumergroup":    "consumer group",
	"customdict":       "custom dictionaries",
	"db":               "database",
	"ebpf":             "eBPF",
	"geoip":            "GeoIP",
	"gnmi":             "gNMI",
	"http":             "HTTP",
	"httpserver":       "HTTP server",
	"kafka":            "Kafka",
	"kafkainput":       "Kafka input",
	"kafkaoutput":      "Kafka output",
	"lpm":              "LPM",
	"netflow":          "NetFlow",
	"nlri":             "NLRI",
	"notapplied":       "not applied",
	"notfull":          "not full",
	"remotedatasource": "remote data source",
	"sctp":             "SCTP",
	"sflow":            "sFlow",
	"snmp":             "SNMP",
	"tcp":              "TCP",
	"udp":              "UDP",
}

// akvoradoDashboard builds a dashboard with a panel for each metric.
func akvoradoDashboard(infos []metrics.Info) *board {
	b := newBoard("akvorado", "Akvorado metrics",
		"Metrics of the Akvorado services. The panels below the overview are generated from the metrics declared in the source code.")
	b.addRow("Overview", false, overviewPanels()...)

	for _, service := range services {
		// A row for each subsystem
		var title string
		var panels []*panel
		flush := func() {
			if len(panels) > 0 {
				b.addSparseRow(title, panels...)
			}
			panels = nil
		}
		for _, info := range infos {
			rest, ok := strings.CutPrefix(info.Name, fmt.Sprintf("%s_", service.prefix))
			if !ok {
				continue
			}
			subsystem, name, ok := strings.Cut(rest, "_")
			if slices.Contains(sharedPrefixes, service.prefix) || !ok {
				subsystem, name = "", rest
			}
			current := service.title
			if subsystem != "" {
				if spelling, ok := spellings[subsystem]; ok {
					subsystem = spelling
				}
				current = fmt.Sprintf("%s: %s", service.title, subsystem)
			}
			if current != title {
				flush()
				title = current
			}
			panels = append(panels,
				metricPanel(info, name, slices.Contains(sharedPrefixes, service.prefix)))
		}
		flush()
	}

	b.addRow("Logs", true, logPanels(fmt.Sprintf("{%s}", akvoradoServices), "")...)
	return b
}

// overviewPanels returns the panels for the top of the dashboard.
func overviewPanels() []*panel {
	return []*panel{
		flowPathPanel(),
		servicesPanel(),
		timeseriesPanel("Received packets",
			"Flow packets received by the inlet from the exporters.",
			"pps",
			target{`sum(rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval]))`, "UDP"},
			target{`sum(rate(akvorado_inlet_flow_input_tcp_messages_total[$__rate_interval]))`, "TCP"},
			target{`sum(rate(akvorado_inlet_flow_input_sctp_messages_total[$__rate_interval]))`, "SCTP"}),
		timeseriesPanel("Processed flows",
			"Flows decoded by the outlet and flows sent to ClickHouse. Both should match.",
			"ops",
			target{`sum(rate(akvorado_outlet_core_received_flows_total[$__rate_interval]))`, "received"},
			target{`sum(rate(akvorado_outlet_core_forwarded_flows_total[$__rate_interval]))`, "forwarded"}),
		timeseriesPanel("Errors",
			"All error counters, by service. Open the row of the service to find which one increases.",
			"ops",
			target{`sum by (job) (rate({__name__=~"akvorado_.+_errors?_total"}[$__rate_interval]))`, "{{job}}"}),
		timeseriesPanel("Kafka consumer lag",
			"Messages waiting in Kafka for the outlet. It should stay low and stable.",
			"short",
			target{`max(akvorado_outlet_kafkainput_consumergroup_lag_messages)`, "lag"}),
		timeseriesPanel("Kafka messages",
			"Messages sent to Kafka by the inlet and messages received by the outlet. Both should match.",
			"ops",
			target{`sum(rate(akvorado_inlet_kafka_sent_messages_total[$__rate_interval]))`, "sent by inlet"},
			target{`sum(rate(akvorado_outlet_kafkainput_received_messages_total[$__rate_interval]))`, "received by outlet"}),
		timeseriesPanel("ClickHouse insert time",
			"Time spent by the outlet to insert a batch of flows into ClickHouse.",
			"s",
			target{`histogram_quantile(0.5, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`, "p50"},
			target{`histogram_quantile(0.99, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`, "p99"}),
		timeseriesPanel("Memory",
			"Resident memory, by service.",
			"bytes",
			target{`sum by (job) (process_resident_memory_bytes * on (job, instance) group_left () akvorado_cmd_info)`, "{{job}}"}),
		timeseriesPanel("CPU",
			"CPU cores used, by service.",
			"short",
			target{`sum by (job) (rate(process_cpu_seconds_total[$__rate_interval]) * on (job, instance) group_left () akvorado_cmd_info)`, "{{job}}"}),
	}
}

// metricPanel returns a panel for a metric. The query depends on the type of
// the metric.
func metricPanel(info metrics.Info, name string, shared bool) *panel {
	var labels []string
	if shared {
		labels = append(labels, "job")
	}
	for _, label := range info.Labels {
		if !slices.Contains(ignoredLabels, label) {
			labels = append(labels, label)
		}
	}
	sum := "sum"
	if len(labels) > 0 {
		sum = fmt.Sprintf("sum by (%s)", strings.Join(labels, ", "))
	}
	var legend string
	for _, label := range labels {
		legend = strings.TrimSpace(fmt.Sprintf("%s {{%s}}", legend, label))
	}
	if legend == "" {
		legend = name
	}

	counter := info.Type == "counter" || slices.Contains(gaugeCounters, info.Name)
	words := strings.Split(strings.TrimSuffix(name, "_total"), "_")
	for i, word := range words {
		if spelling, ok := spellings[word]; ok {
			words[i] = spelling
		}
	}
	title := strings.Join(words, " ")
	title = fmt.Sprintf("%s%s", strings.ToUpper(title[:1]), title[1:])
	unit := metricUnit(info.Name, counter)

	switch {
	case info.Type == "histogram":
		var targets []target
		for _, quantile := range []string{"0.5", "0.9", "0.99"} {
			targets = append(targets, target{
				fmt.Sprintf(`histogram_quantile(%s, sum by (le) (rate(%s_bucket[$__rate_interval])))`,
					quantile, info.Name),
				fmt.Sprintf("q=%s", quantile),
			})
		}
		return timeseriesPanel(title, info.Help, unit, targets...)
	case info.Type == "summary":
		return timeseriesPanel(title, info.Help, unit,
			target{fmt.Sprintf(`max by (quantile) (%s)`, info.Name), "q={{quantile}}"})
	case counter:
		return timeseriesPanel(title, info.Help, unit,
			target{fmt.Sprintf(`%s (rate(%s[$__rate_interval]))`, sum, info.Name), legend})
	default:
		return timeseriesPanel(title, info.Help, unit,
			target{fmt.Sprintf(`%s (%s)`, sum, info.Name), legend})
	}
}

// metricUnit guesses the Grafana unit from the name of a metric.
func metricUnit(name string, counter bool) string {
	name = strings.TrimSuffix(name, "_total")
	switch {
	case strings.HasSuffix(name, "_bytes") && counter:
		return "Bps"
	case strings.HasSuffix(name, "_bytes"):
		return "bytes"
	case strings.HasSuffix(name, "_seconds"):
		return "s"
	case strings.Contains(name, "_packets") && counter:
		return "pps"
	case counter:
		return "ops"
	default:
		return "short"
	}
}
