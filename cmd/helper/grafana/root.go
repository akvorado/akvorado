// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"fmt"

	"akvorado/cmd/helper/metrics"

	"github.com/grafana/grafana-foundation-sdk/go/cog"
	"github.com/grafana/grafana-foundation-sdk/go/dashboardv2"
)

// docLink returns a link to a page of the documentation of the console.
func docLink(page string) cog.Builder[dashboardv2.DashboardLink] {
	return dashboardv2.NewDashboardLinkBuilder().
		Title("Documentation").
		Type(dashboardv2.DashboardLinkTypeLink).
		Url(fmt.Sprintf("../docs/%s", page)).
		Icon("doc").
		TargetBlank(true)
}

// Generate builds the dashboards specific to Akvorado. The troubleshooting
// dashboard is defined in the troubleshooting documentation.
func Generate(infos []metrics.Info, troubleshootingDoc []byte) ([]Dashboard, error) {
	troubleshooting, err := troubleshootingDashboard(troubleshootingDoc)
	if err != nil {
		return nil, fmt.Errorf("unable to build the troubleshooting dashboard: %w", err)
	}
	var dashboards []Dashboard
	for _, d := range []struct {
		path  string
		board *board
		link  cog.Builder[dashboardv2.DashboardLink]
	}{
		{"akvorado/akvorado.json", akvoradoDashboard(infos), docLink("metrics")},
		{"akvorado/troubleshooting.json", troubleshooting, docLink("troubleshooting")},
	} {
		content, err := d.board.render(d.link)
		if err != nil {
			return nil, err
		}
		dashboards = append(dashboards, Dashboard{Path: d.path, Content: content})
	}
	return dashboards, nil
}
