// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package customdict

import "akvorado/common/reporter"

type metrics struct {
	entries *reporter.GaugeVec
	updates *reporter.CounterVec
	errors  *reporter.CounterVec
}

// initMetrics initialize the metrics for the custom dictionaries component.
func (c *Component) initMetrics() {
	c.metrics.entries = c.r.GaugeVec(
		reporter.GaugeOpts{
			Name: "entries",
			Help: "Number of entries in a custom dictionary.",
		},
		[]string{"dictionary"},
	)
	c.metrics.updates = c.r.CounterVec(
		reporter.CounterOpts{
			Name: "updates_total",
			Help: "Number of times a custom dictionary was loaded.",
		},
		[]string{"dictionary"},
	)
	c.metrics.errors = c.r.CounterVec(
		reporter.CounterOpts{
			Name: "errors_total",
			Help: "Number of errors while loading a custom dictionary.",
		},
		[]string{"dictionary"},
	)
}
