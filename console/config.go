// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package console

import (
	"net/http"
	"strings"
	"time"

	"akvorado/common/helpers"
	"akvorado/common/httpserver"
	"akvorado/console/query"
)

// Configuration describes the configuration for the console component.
type Configuration struct {
	// ServeLiveFS serve files from the filesystem instead of the embedded versions.
	ServeLiveFS bool `yaml:"-"`
	// URLPrefix is the URL path prefix where the console is hosted (e.g. "/akvorado/").
	// It must start and end with a slash. Defaults to "/".
	// When set, the server registers handlers under the prefix and injects a
	// <base href="..."> tag into index.html so that relative asset and API paths
	// resolve correctly.
	URLPrefix string `mapstructure:"url-prefix" yaml:"url-prefix"`
	// DefaultVisualizeOptions define some defaults for the "visualize" tab.
	DefaultVisualizeOptions VisualizeOptionsConfiguration
	// HomepageTopWidgets defines the list of widgets to display on the home page.
	HomepageTopWidgets []HomepageTopWidget
	// HomepageTopWidgetsFilter defines the filter to use for the top widgets on
	// the home page. It is written for the source direction.
	HomepageTopWidgetsFilter query.Filter
	// HomepageGraphFilter defines the filter to use for the homepage graph
	HomepageGraphFilter query.Filter
	// HomepageGraphTimeRange defines the time range to use for the homepage graph
	HomepageGraphTimeRange time.Duration `validate:"min=1m"`
	// DimensionsLimit put an upper limit to the number of dimensions to return.
	DimensionsLimit int `validate:"min=10"`
	// Branding enables some branding on the console
	Branding bool
	// MinimumInterval is the smallest interval between two points of a graph.
	MinimumInterval time.Duration `validate:"min=0s"`
	// CacheTTL tells how long to keep the most costly requests in cache.
	CacheTTL time.Duration `validate:"min=5s"`
	// Authorization defines what an authenticated user is allowed to see.
	Authorization AuthorizationConfiguration
}

// HomepageTopWidget represents a top widget on the homepage.
type HomepageTopWidget int

const (
	// HomepageTopWidgetSrcAS shows the top source AS
	HomepageTopWidgetSrcAS HomepageTopWidget = iota + 1
	// HomepageTopWidgetDstAS shows the top destination AS
	HomepageTopWidgetDstAS
	// HomepageTopWidgetSrcCountry shows the top source countries
	HomepageTopWidgetSrcCountry
	// HomepageTopWidgetDstCountry shows the top destination countries
	HomepageTopWidgetDstCountry
	// HomepageTopWidgetSrcPort shows the top source ports
	HomepageTopWidgetSrcPort
	// HomepageTopWidgetDstPort shows the top destination ports
	HomepageTopWidgetDstPort
	// HomepageTopWidgetExporter shows the top exporters
	HomepageTopWidgetExporter
	// HomepageTopWidgetProtocol shows the top IP protocols
	HomepageTopWidgetProtocol
	// HomepageTopWidgetEtype shows the top ethernet types
	HomepageTopWidgetEtype
)

// VisualizeOptionsConfiguration defines options for the "visualize" tab.
type VisualizeOptionsConfiguration struct {
	// GraphType tells the type of the graph we request
	GraphType string `json:"graphType" validate:"oneof=stacked stacked100 lines grid sankey"`
	// Start is the start time (as a string)
	Start string `json:"start" validate:"required"`
	// End is the end time (as string)
	End string `json:"end" validate:"required"`
	// Filter  is the the filter string
	Filter string `json:"filter"`
	// Dimensions is the array of dimensions to use
	Dimensions []query.Column `json:"dimensions"`
	// Limit is the default limit to use
	Limit int `json:"limit" validate:"min=5"`
	// LimitType is the default limitType to use
	LimitType string `json:"limitType" validate:"oneof=avg max last"`
	// Bidirectional tells if a graph should be bidirectional (all except sankey)
	Bidirectional bool `json:"bidirectional"`
	// PreviousPeriod tells if a graph should display the previous period (for stacked)
	PreviousPeriod bool `json:"previousPeriod"`
}

// DefaultConfiguration represents the default configuration for the console component.
func DefaultConfiguration() Configuration {
	return Configuration{
		URLPrefix: "/",
		DefaultVisualizeOptions: VisualizeOptionsConfiguration{
			GraphType:  "stacked",
			Start:      "6 hours ago",
			End:        "now",
			Filter:     "InIfBoundary = external",
			Dimensions: []query.Column{query.NewColumn("SrcAS")},
			Limit:      10,
			LimitType:  "avg",
		},
		HomepageTopWidgets: []HomepageTopWidget{
			HomepageTopWidgetSrcAS,
			HomepageTopWidgetSrcPort,
			HomepageTopWidgetProtocol,
			HomepageTopWidgetSrcCountry,
			HomepageTopWidgetEtype,
		},
		HomepageTopWidgetsFilter: query.NewFilter("InIfBoundary = external"),
		DimensionsLimit:          50,
		CacheTTL:                 3 * time.Hour,
		HomepageGraphFilter:      query.NewFilter("InIfBoundary = external"),
		HomepageGraphTimeRange:   24 * time.Hour,
		Authorization:            AuthorizationConfiguration{Rules: []AuthorizationRule{}},
	}
}

// urlPrefix returns the canonical URL prefix, always starting and ending with "/".
func (c *Component) urlPrefix() string {
	prefix := c.config.URLPrefix
	if prefix == "" || prefix == "/" {
		return "/"
	}
	if !strings.HasPrefix(prefix, "/") {
		prefix = "/" + prefix
	}
	if !strings.HasSuffix(prefix, "/") {
		prefix = prefix + "/"
	}
	return prefix
}

func (c *Component) configHandlerFunc(w http.ResponseWriter, _ *http.Request) {
	dimensions := []string{}
	truncatable := []string{}
	for _, column := range c.d.Schema.Columns() {
		if column.ConsoleNotDimension || column.Disabled {
			continue
		}
		dimensions = append(dimensions, column.Name)
		if column.ConsoleTruncateIP {
			truncatable = append(truncatable, column.Name)
		}
	}
	httpserver.WriteJSON(w, http.StatusOK, helpers.M{
		"version":                 helpers.AkvoradoVersion,
		"defaultVisualizeOptions": c.config.DefaultVisualizeOptions,
		"dimensionsLimit":         c.config.DimensionsLimit,
		"dimensions":              dimensions,
		"truncatable":             truncatable,
		"homepageTopWidgets":      c.config.HomepageTopWidgets,
		"branding":                c.config.Branding,
	})
}
