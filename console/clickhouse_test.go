// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package console

import (
	"testing"
	"time"

	"akvorado/common/helpers"

	"go.uber.org/mock/gomock"
)

func TestRefreshFlowsTables(t *testing.T) {
	c, _, mockConn, _ := NewMock(t, DefaultConfiguration())
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(), `
SELECT name
FROM system.tables
WHERE database=currentDatabase()
AND (table = 'flows' OR match(table, '^flows_[0-9]'))
AND table NOT LIKE '%_local'
AND (engine LIKE '%MergeTree' OR engine = 'Distributed')
`).
		Return(nil).
		SetArg(1, []struct {
			Name string `ch:"name"`
		}{
			{"flows"},
			{"flows_1h0m0s"},
			{"flows_1m0s"},
			{"flows_5m0s"},
		})
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(), `SELECT MIN(TimeReceived) AS t FROM flows`).
		Return(nil).
		SetArg(1, []struct {
			T time.Time `ch:"t"`
		}{{time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC)}})
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(), `SELECT MIN(TimeReceived) AS t FROM flows_1h0m0s`).
		Return(nil).
		SetArg(1, []struct {
			T time.Time `ch:"t"`
		}{{time.Date(2022, 1, 10, 15, 45, 10, 0, time.UTC)}})
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(), `SELECT MIN(TimeReceived) AS t FROM flows_1m0s`).
		Return(nil).
		SetArg(1, []struct {
			T time.Time `ch:"t"`
		}{{time.Date(2022, 4, 20, 15, 45, 10, 0, time.UTC)}})
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(), `SELECT MIN(TimeReceived) AS t FROM flows_5m0s`).
		Return(nil).
		SetArg(1, []struct {
			T time.Time `ch:"t"`
		}{{time.Date(2022, 2, 10, 15, 45, 10, 0, time.UTC)}})
	if err := c.refreshFlowsTables(); err != nil {
		t.Fatalf("refreshFlowsTables() error:\n%+v", err)
	}

	expected := []flowsTable{
		{"flows", time.Duration(0), time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC)},
		{"flows_1h0m0s", time.Hour, time.Date(2022, 1, 10, 15, 45, 10, 0, time.UTC)},
		{"flows_1m0s", time.Minute, time.Date(2022, 4, 20, 15, 45, 10, 0, time.UTC)},
		{"flows_5m0s", 5 * time.Minute, time.Date(2022, 2, 10, 15, 45, 10, 0, time.UTC)},
	}
	if diff := helpers.Diff(c.flowsTables, expected); diff != "" {
		t.Fatalf("refreshFlowsTables() diff:\n%s", diff)
	}
}

// testResolution is the resolution used by the query tests. It is fixed so
// that the expected queries only differ by what the input changes.
var testResolution = resolution{
	Table:         "flows",
	Interval:      60,
	TableInterval: time.Minute,
}

// resolvedFor builds the expected value of forRange() out of the interesting
// bits: the interval-aligned time range and the toStartOfInterval correction.
// The exact SQL wording is pinned by the query tests, so this test can stay
// about the arithmetic.
func resolvedFor(r resolution, start, end string, offset uint64) resolved {
	parse := func(value string) time.Time {
		when, err := time.ParseInLocation("2006-01-02 15:04:05", value, time.UTC)
		if err != nil {
			panic(err)
		}
		return when
	}
	return resolved{
		Table:    r.Table,
		Interval: r.Interval,
		Start:    parse(start),
		End:      parse(end),
		Offset:   offset,
	}
}

func TestResolve(t *testing.T) {
	cases := []struct {
		Description string
		Tables      []flowsTable
		Context     inputContext
		Expected    resolved
	}{
		{
			Description: "no table known yet",
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 1, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 1),
		}, {
			Description: "main table required",
			Context: inputContext{
				Start:             time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:               time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				MainTableRequired: true,
				Points:            86400,
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 1, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 1),
		}, {
			Description: "only flows table available",
			Tables:      []flowsTable{{"flows", 0, time.Date(2022, 3, 10, 15, 45, 10, 0, time.UTC)}},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 1, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 1),
		}, {
			Description: "only flows table and out of range request",
			Tables:      []flowsTable{{"flows", 0, time.Date(2022, 4, 10, 22, 45, 10, 0, time.UTC)}},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 1, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 1),
		}, {
			Description: "select consolidated table",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows_1m0s", Interval: 120, TableInterval: time.Minute},
				"2022-04-10 15:45:00", "2022-04-11 15:45:00", 60),
		}, {
			Description: "select consolidated table out of range",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 10, 17, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows_1m0s", Interval: 120, TableInterval: time.Minute},
				"2022-04-10 15:45:00", "2022-04-11 15:45:00", 60),
		}, {
			Description: "select flows table out of range",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 16, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 10, 17, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 120, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 50),
		}, {
			Description: "use flows table for resolution",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 10, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 3, 10, 10, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 2880, // 30-second resolution
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 30, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 20),
		}, {
			Description: "select flows table with better resolution",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 16, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 3, 10, 17, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 2880, // 30-second resolution
			},
			Expected: resolvedFor(resolution{Table: "flows", Interval: 30, TableInterval: time.Second},
				"2022-04-10 15:45:10", "2022-04-11 15:45:10", 20),
		}, {
			Description: "select consolidated table with better resolution",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows_1m0s", Interval: 120, TableInterval: time.Minute},
				"2022-04-10 15:45:00", "2022-04-11 15:45:00", 60),
		}, {
			Description: "select consolidated table with better range",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 10, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 46, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 46, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows_5m0s", Interval: 300, TableInterval: 5 * time.Minute},
				"2022-04-10 15:45:00", "2022-04-11 15:45:00", 300),
		}, {
			Description: "select best resolution when equality for oldest data",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 22, 40, 55, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 10, 22, 40, 0, 0, time.UTC)},
				{"flows_1h0m0s", time.Hour, time.Date(2022, 4, 10, 22, 0, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 46, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 46, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: resolvedFor(resolution{Table: "flows_1m0s", Interval: 120, TableInterval: time.Minute},
				"2022-04-10 15:46:00", "2022-04-11 15:46:00", 120),
		}, {
			Description: "small interval outside main table expiration",
			Tables: []flowsTable{
				{"flows", time.Duration(0), time.Date(2022, 11, 6, 12, 0, 0, 0, time.UTC)},
				{"flows_1h0m0s", time.Hour, time.Date(2022, 4, 25, 18, 0, 0, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 11, 14, 12, 0, 0, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 8, 23, 12, 0, 0, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 10, 30, 1, 0, 0, 0, time.UTC),
				End:    time.Date(2022, 10, 30, 12, 0, 0, 0, time.UTC),
				Points: 200,
			},
			Expected: resolvedFor(resolution{Table: "flows_5m0s", Interval: 300, TableInterval: 5 * time.Minute},
				"2022-10-30 01:00:00", "2022-10-30 12:00:00", 300),
		},
	}

	c, _, _, _ := NewMock(t, DefaultConfiguration())
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			ctx := contextWithFlowsTables(t.Context(), tc.Tables)
			got := c.resolve(ctx, tc.Context)
			if diff := helpers.Diff(got.forRange(tc.Context.Start, tc.Context.End), tc.Expected); diff != "" {
				t.Fatalf("resolve().forRange() (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestComputeBestTableAndInterval(t *testing.T) {
	cases := []struct {
		Description string
		Tables      []flowsTable
		Context     inputContext
		Expected    tableIntervalOutput
	}{
		{
			Description: "only flows table",
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "only flows table, require main",
			Context: inputContext{
				Start:             time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:               time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				MainTableRequired: true,
				Points:            86400,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "only flows table available, out of range",
			Tables:      []flowsTable{{"flows", 0, time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC)}},
			Context: inputContext{
				Start:  time.Date(2022, 4, 8, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 9, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "consolidated table with better resolution",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution,
			},
			Expected: tableIntervalOutput{Table: "flows_1m0s", Interval: 60},
		}, {
			Description: "consolidated table available, but main required",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:             time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:               time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points:            720, // 2-minute resolution,
				MainTableRequired: true,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "consolidated table available, but out of range",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 3, 10, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 20, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 20, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "consolidated table available, main table required, out of range",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 20, 22, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 2, 22, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:             time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:               time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points:            720, // 2-minute resolution,
				MainTableRequired: true,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "empty flows tables list",
			Tables:      []flowsTable{},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 86400,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "target interval smaller than 1 second",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 10, 15, 45, 20, 0, time.UTC), // 10 seconds with many points
				Points: 100000,
			},
			Expected: tableIntervalOutput{Table: "flows", Interval: 1},
		}, {
			Description: "multiple tables with same resolution, choose oldest data",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 10, 12, 45, 10, 0, time.UTC)},
				{"flows_1m0s_a", time.Minute, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
				{"flows_1m0s_b", time.Minute, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // 2-minute resolution
			},
			Expected: tableIntervalOutput{Table: "flows_1m0s_b", Interval: 60},
		}, {
			Description: "choose best resolution below target interval",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
				{"flows_10s", 10 * time.Second, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
				{"flows_30s", 30 * time.Second, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
				{"flows_2m0s", 2 * time.Minute, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 1440, // 1-minute target interval
			},
			Expected: tableIntervalOutput{Table: "flows_30s", Interval: 30},
		}, {
			Description: "all tables out of range, choose table with oldest data",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 15, 12, 45, 10, 0, time.UTC)},
				{"flows_1m0s", time.Minute, time.Date(2022, 4, 14, 12, 45, 10, 0, time.UTC)},
				{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 12, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720,
			},
			Expected: tableIntervalOutput{Table: "flows_5m0s", Interval: 300},
		}, {
			Description: "resolution exactly matches target interval",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
				{"flows_2m0s", 2 * time.Minute, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 720, // Exactly 2-minute interval
			},
			Expected: tableIntervalOutput{Table: "flows_2m0s", Interval: 120},
		}, {
			Description: "sub-second resolution gets clamped to 1 second",
			Tables: []flowsTable{
				{"flows", 0, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
				{"flows_100ms", 100 * time.Millisecond, time.Date(2022, 4, 9, 12, 45, 10, 0, time.UTC)},
			},
			Context: inputContext{
				Start:  time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC),
				End:    time.Date(2022, 4, 11, 15, 45, 10, 0, time.UTC),
				Points: 8640000, // Very high resolution request
			},
			Expected: tableIntervalOutput{Table: "flows_100ms", Interval: 1}, // Clamped to 1 second
		},
	}

	c, _, _, _ := NewMock(t, DefaultConfiguration())
	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			ctx := contextWithFlowsTables(t.Context(), tc.Tables)
			table, interval, _ := c.computeTableAndInterval(ctx, tc.Context)
			got := tableIntervalOutput{
				Table:    table,
				Interval: uint64(interval.Seconds()),
			}
			if diff := helpers.Diff(got, tc.Expected); diff != "" {
				t.Fatalf("ComputeBestTableAndInterval(): (-got, +want):\n%s", diff)
			}
		})
	}
}

func TestMinimumInterval(t *testing.T) {
	tables := []flowsTable{
		{"flows", 0, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
		{"flows_1m0s", time.Minute, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
		{"flows_5m0s", 5 * time.Minute, time.Date(2022, 4, 8, 12, 45, 10, 0, time.UTC)},
	}
	cases := []struct {
		Description     string
		MinimumInterval time.Duration
		Duration        time.Duration
		Expected        tableIntervalOutput
	}{
		{
			Description: "1 hour, no minimum",
			Duration:    time.Hour,
			Expected:    tableIntervalOutput{Table: "flows", Interval: 18},
		}, {
			Description:     "1 hour, 1 minute minimum",
			MinimumInterval: time.Minute,
			Duration:        time.Hour,
			Expected:        tableIntervalOutput{Table: "flows_1m0s", Interval: 60},
		}, {
			Description: "24 hours, no minimum",
			Duration:    24 * time.Hour,
			Expected:    tableIntervalOutput{Table: "flows_5m0s", Interval: 300},
		}, {
			Description:     "24 hours, 1 minute minimum",
			MinimumInterval: time.Minute,
			Duration:        24 * time.Hour,
			Expected:        tableIntervalOutput{Table: "flows_5m0s", Interval: 300},
		}, {
			Description:     "24 hours, 10 minutes minimum",
			MinimumInterval: 10 * time.Minute,
			Duration:        24 * time.Hour,
			Expected:        tableIntervalOutput{Table: "flows_5m0s", Interval: 600},
		},
	}

	for _, tc := range cases {
		t.Run(tc.Description, func(t *testing.T) {
			config := DefaultConfiguration()
			config.MinimumInterval = tc.MinimumInterval
			c, _, _, _ := NewMock(t, config)
			ctx := contextWithFlowsTables(t.Context(), tables)
			start := time.Date(2022, 4, 10, 15, 45, 10, 0, time.UTC)
			r := c.resolve(ctx, inputContext{
				Start:  start,
				End:    start.Add(tc.Duration),
				Points: 200,
			})
			got := tableIntervalOutput{Table: r.Table, Interval: r.Interval}
			if diff := helpers.Diff(got, tc.Expected); diff != "" {
				t.Fatalf("resolve() (-got, +want):\n%s", diff)
			}
		})
	}
}
