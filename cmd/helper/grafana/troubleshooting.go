// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import "fmt"

// troubleshootingDashboard builds a dashboard following the path of a flow, as
// the troubleshooting documentation does.
func troubleshootingDashboard() *board {
	b := newBoard("akvorado-troubleshooting", "Akvorado troubleshooting",
		"Follow a flow from the exporters to ClickHouse to find where it stops. Each row matches a section of the troubleshooting documentation.")

	freeDisk := target{
		`min by (mountpoint) (node_filesystem_avail_bytes{fstype!~"tmpfs|overlay|squashfs|ramfs|efivarfs|vfat"} / node_filesystem_size_bytes)`,
		"{{mountpoint}}",
	}
	b.addRow("At a glance", false,
		servicesPanel(),
		statPanel("Received packets",
			"Flow packets received by the inlet. Zero means that no exporter reaches Akvorado.",
			"pps",
			`sum(rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval])) or vector(0)`,
			threshold("red"), threshold("blue", 0.001)).size(4, 7),
		statPanel("Forwarded flows",
			"Flows sent to ClickHouse by the outlet. Zero means that the pipeline is stuck.",
			"ops",
			`sum(rate(akvorado_outlet_core_forwarded_flows_total[$__rate_interval])) or vector(0)`,
			threshold("red"), threshold("blue", 0.001)).size(4, 7),
		statPanel("Flows with errors",
			"Flows dropped by the outlet. See the outlet row for the reason.",
			"ops",
			`sum(rate(akvorado_outlet_core_flows_errors_total[$__rate_interval])) or vector(0)`,
			threshold("blue"), threshold("orange", 0.001)).size(4, 7),
		statPanel("Kafka consumer lag",
			"Messages waiting in Kafka for the outlet. It should stay low and stable.",
			"short",
			`max(akvorado_outlet_kafkainput_consumergroup_lag_messages)`,
			threshold("blue"), threshold("orange", 100000), threshold("red", 1000000)).size(4, 7),
	)

	b.addRow("Inlet", false,
		timeseriesPanel("Packets received from exporters",
			"Each exporter should be listed. When one is missing, check its configuration and use tcpdump to check that packets reach the host.",
			"pps",
			target{`sum by (exporter) (rate(akvorado_inlet_flow_input_udp_packets_total[$__rate_interval]))`, "{{exporter}}"}),
		timeseriesPanel("Packets dropped",
			"Packets dropped by the kernel because the inlet is too slow, and errors when receiving. Both should be zero.",
			"pps",
			target{`sum(rate(akvorado_inlet_flow_input_udp_in_dropped_packets_total[$__rate_interval]))`, "dropped"},
			target{`sum(rate(akvorado_inlet_flow_input_udp_errors_total[$__rate_interval]))`, "errors"}),
		timeseriesPanel("Messages sent to Kafka",
			"Each exporter should be listed. When there is nothing here, look for errors below and check Kafka.",
			"ops",
			target{`sum by (exporter) (rate(akvorado_inlet_kafka_sent_messages_total[$__rate_interval]))`, "{{exporter}}"},
			target{`sum(rate(akvorado_inlet_kafka_errors_total[$__rate_interval]))`, "errors"}),
	)

	b.addRow("Kafka", false,
		timeseriesPanel("Messages in and out",
			"Messages sent by the inlet and messages received by the outlet. Both should match.",
			"ops",
			target{`sum(rate(akvorado_inlet_kafka_sent_messages_total[$__rate_interval]))`, "sent by inlet"},
			target{`sum(rate(akvorado_outlet_kafkainput_received_messages_total[$__rate_interval]))`, "received by outlet"}),
		timeseriesPanel("Consumer lag",
			"Messages not yet processed by the outlet. When it keeps increasing, the outlet is too slow: check the scaling documentation.",
			"short",
			target{`max(akvorado_outlet_kafkainput_consumergroup_lag_messages)`, "lag"}),
		timeseriesPanel("Outlet workers",
			"Workers consuming from Kafka. The outlet adds workers when ClickHouse can accept more flows.",
			"short",
			target{`sum(akvorado_outlet_kafkainput_workers)`, "workers"},
			target{`max(akvorado_outlet_kafkainput_max_workers)`, "maximum"}),
	)

	b.addRow("Outlet", false,
		timeseriesPanel("Flow pipeline",
			"Raw flows are messages from Kafka. They are decoded to flows, enriched, then forwarded. When raw flows do not become received flows, there is a decoding problem. When received flows are not forwarded, there is an enrichment problem.",
			"ops",
			target{`sum(rate(akvorado_outlet_core_received_raw_flows_total[$__rate_interval]))`, "raw flows"},
			target{`sum(rate(akvorado_outlet_core_received_flows_total[$__rate_interval]))`, "received flows"},
			target{`sum(rate(akvorado_outlet_core_forwarded_flows_total[$__rate_interval]))`, "forwarded flows"}),
		timeseriesPanel("Decoding errors",
			"Errors while decoding flows. A few errors are expected with NetFlow until the templates are received.",
			"ops",
			target{`sum by (error) (rate(akvorado_outlet_flow_decoder_netflow_errors_total[$__rate_interval]))`, "NetFlow: {{error}}"},
			target{`sum by (error) (rate(akvorado_outlet_flow_decoder_sflow_errors_total[$__rate_interval]))`, "sFlow: {{error}}"},
			target{`sum by (name) (rate(akvorado_outlet_flow_decoder_errors_total[$__rate_interval]))`, "{{name}}"},
			target{`sum(rate(akvorado_outlet_core_raw_flows_errors_total[$__rate_interval]))`, "raw flows"}),
		timeseriesPanel("NetFlow records",
			"With only options records and no data records, the exporter does not export flows: check that the flow monitor is attached to interfaces with traffic.",
			"ops",
			target{`sum by (type) (rate(akvorado_outlet_flow_decoder_netflow_records_total[$__rate_interval]))`, "{{type}}"}),
		timeseriesPanel("Enrichment errors",
			"Flows dropped by the outlet. \"metadata missing\" points to SNMP or gNMI. \"sampling rate missing\" is expected at start only. \"input and output interfaces missing\" is to fix on the exporter.",
			"ops",
			target{`sum by (error) (rate(akvorado_outlet_core_flows_errors_total[$__rate_interval]))`, "{{error}}"}),
		timeseriesPanel("Metadata requests",
			"Requests to get the names of exporters and interfaces, by provider. Errors mean that an exporter does not answer, for example because of a wrong SNMP community.",
			"ops",
			target{`sum(rate(akvorado_outlet_metadata_provider_requests_total[$__rate_interval]))`, "requests"},
			target{`sum(rate(akvorado_outlet_metadata_provider_errors_total[$__rate_interval]))`, "errors"},
			target{`sum(rate(akvorado_outlet_metadata_provider_skips_total[$__rate_interval]))`, "no answer"}),
		timeseriesPanel("SNMP errors by exporter",
			"Failed SNMP requests for each exporter.",
			"ops",
			target{`sum by (exporter) (rate(akvorado_outlet_metadata_provider_snmp_poller_error_requests_total[$__rate_interval]))`, "{{exporter}}"}),
	)

	b.addRow("ClickHouse", false,
		timeseriesPanel("Flows sent to ClickHouse",
			"Flows inserted into ClickHouse by the outlet.",
			"ops",
			target{`sum(rate(akvorado_outlet_clickhouse_flow_per_batch_sum[$__rate_interval]))`, "flows"}),
		timeseriesPanel("Insert errors",
			"Errors while inserting into ClickHouse. It should be zero.",
			"ops",
			target{`sum by (error) (rate(akvorado_outlet_clickhouse_errors_total[$__rate_interval]))`, "{{error}}"}),
		timeseriesPanel("Insert time",
			"Time to insert a batch of flows. When it is high, ClickHouse is too slow.",
			"s",
			target{`histogram_quantile(0.5, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`, "p50"},
			target{`histogram_quantile(0.99, sum by (le) (rate(akvorado_outlet_clickhouse_insert_time_seconds_bucket[$__rate_interval])))`, "p99"}),
	)

	b.addRow("Host", false,
		newPanel("Free disk space",
			"A full disk is a common cause of failure. This needs the node exporter.",
			timeseriesViz("percentunit", freeDisk).Max(1),
			promQueries(freeDisk)...),
		timeseriesPanel("Container restarts",
			"A container starting again and again is not healthy: check its logs. This needs cAdvisor.",
			"short",
			target{`sum by (name) (changes(container_start_time_seconds[$__rate_interval]))`, "{{name}}"}),
		timeseriesPanel("Container memory",
			"Memory used by each container. This needs cAdvisor.",
			"bytes",
			target{`sum by (name) (container_memory_rss)`, "{{name}}"}),
	)

	b.addRow("Logs", false,
		logPanels(fmt.Sprintf(`{%s, level=~"warning|error|critical"}`, akvoradoServices))...)
	return b
}
