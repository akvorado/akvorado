// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"akvorado/cmd/helper/grafana"

	"github.com/spf13/cobra"
)

var grafanaCommunity bool

// grafanaTroubleshootingDoc is the path to the annotated troubleshooting
// documentation.
const grafanaTroubleshootingDoc = "console/data/docs/12-troubleshooting.md"

// grafanaCmd generates the Grafana dashboards for Akvorado and fetch community
// dashboards for the dependencies.
var grafanaCmd = &cobra.Command{
	Use:   "grafana DIRECTORY",
	Short: "Generate Grafana dashboards",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var dashboards []grafana.Dashboard
		if grafanaCommunity {
			var err error
			dashboards, err = grafana.FetchCommunity(cmd.Context(), http.DefaultClient)
			if err != nil {
				return err
			}
		} else {
			m, err := loadMetrics()
			if err != nil {
				return err
			}
			doc, err := os.ReadFile(grafanaTroubleshootingDoc)
			if err != nil {
				return fmt.Errorf("unable to read the troubleshooting documentation: %w", err)
			}
			dashboards, err = grafana.Generate(m, doc)
			if err != nil {
				return err
			}
		}
		for _, d := range dashboards {
			path := filepath.Join(args[0], d.Path)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return fmt.Errorf("unable to create directory for %q: %w", path, err)
			}
			if err := os.WriteFile(path, d.Content, 0o644); err != nil {
				return fmt.Errorf("unable to write %q: %w", path, err)
			}
		}
		return nil
	},
}

func init() {
	grafanaCmd.Flags().BoolVar(&grafanaCommunity, "community", false, "Fetch the community dashboards")
	RootCmd.AddCommand(grafanaCmd)
}
