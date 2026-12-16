// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package grafana

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

// docHeadingRegex matches the title of a section of the documentation.
var docHeadingRegex = regexp.MustCompile(`^#+ (.+)$`)

// docBlock is the YAML content of a comment starting with "<!-- grafana". Its
// panels go to the row named after the current section.
type docBlock struct {
	// Description is the description of the dashboard.
	Description string     `yaml:"description"`
	Panels      []docPanel `yaml:"panels"`
}

// docPanel is the definition of a panel.
type docPanel struct {
	// Type is timeseries when empty. It can also be services or logs.
	Type        string   `yaml:"type"`
	Title       string   `yaml:"title"`
	Description string   `yaml:"description"`
	Unit        string   `yaml:"unit"`
	Max         *float64 `yaml:"max"`
	Queries     []struct {
		Expr   string `yaml:"expr"`
		Legend string `yaml:"legend"`
	} `yaml:"queries"`
	// Selector is the LogQL stream selector of a logs panel.
	Selector string `yaml:"selector"`
}

// build returns the panels for a definition.
func (p docPanel) build() ([]*panel, error) {
	targets := make([]target, len(p.Queries))
	for i, query := range p.Queries {
		targets[i] = target{query.Expr, query.Legend}
	}
	switch p.Type {
	case "", "timeseries":
		if p.Title == "" || len(targets) == 0 {
			return nil, errors.New("a panel needs a title and queries")
		}
		viz := timeseriesViz(p.Unit, targets...)
		if p.Max != nil {
			viz.Max(*p.Max)
		}
		return []*panel{newPanel(p.Title, p.Description, viz, promQueries(targets...)...)}, nil
	case "services":
		return []*panel{servicesPanel()}, nil
	case "logs":
		if p.Selector == "" {
			return nil, errors.New("a logs panel needs a selector")
		}
		return logPanels(p.Selector, p.Description), nil
	}
	return nil, fmt.Errorf("unknown panel type %q", p.Type)
}

// troubleshootingDashboard builds a dashboard from the comments of the
// troubleshooting documentation. Each section with panels is a row.
func troubleshootingDashboard(doc []byte) (*board, error) {
	var description, section string
	var rows []string
	var comment []string
	panels := map[string][]*panel{}
	inCode := false
	inComment := false
	for line := range strings.SplitSeq(string(doc), "\n") {
		switch {
		case inComment && line != "-->":
			comment = append(comment, line)
			continue
		case inComment:
			inComment = false
		case strings.HasPrefix(line, "```"):
			inCode = !inCode
			continue
		case inCode:
			continue
		case line == "<!-- grafana":
			inComment = true
			comment = nil
			continue
		default:
			if match := docHeadingRegex.FindStringSubmatch(line); match != nil {
				section = match[1]
			}
			continue
		}

		content := strings.Join(comment, "\n")
		var block docBlock
		if err := yaml.Load([]byte(content), &block, yaml.WithKnownFields()); err != nil {
			return nil, fmt.Errorf("unable to parse %q: %w", content, err)
		}
		if block.Description != "" {
			description = block.Description
		}
		if len(block.Panels) == 0 {
			continue
		}
		if section == "" {
			return nil, fmt.Errorf("no section for the panels in %q", content)
		}
		if _, ok := panels[section]; !ok {
			rows = append(rows, section)
		}
		for _, p := range block.Panels {
			built, err := p.build()
			if err != nil {
				return nil, fmt.Errorf("section %q, panel %q: %w", section, p.Title, err)
			}
			panels[section] = append(panels[section], built...)
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("no panel defined for the troubleshooting dashboard")
	}

	b := newBoard("akvorado-troubleshooting", "Akvorado troubleshooting", description)
	for _, row := range rows {
		b.addRow(row, false, panels[row]...)
	}
	return b, nil
}
