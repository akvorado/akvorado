// SPDX-FileCopyrightText: 2022 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

package console

import (
	"net"
	"reflect"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"go.uber.org/mock/gomock"

	"akvorado/common/clickhousedb/mocks"
	"akvorado/common/helpers"
	sb "akvorado/common/sqlbuilder"
	"akvorado/console/query"
)

func TestWidgetLastFlow(t *testing.T) {
	_, h, mockConn := NewMock(t, DefaultConfiguration())

	ctrl := gomock.NewController(t)
	mockRows := mocks.NewMockRows(ctrl)
	mockConn.EXPECT().Query(gomock.Any(), sb.SQLMatcher(t, `
SELECT * EXCEPT (DstCommunities, DstLargeCommunities),
 arrayMap(c -> concat(toString(bitShiftRight(c, 16)), ':', toString(bitAnd(c, 0xffff))), DstCommunities) AS DstCommunities,
 arrayMap(c -> concat(toString(bitAnd(bitShiftRight(c, 64), 0xffffffff)), ':', toString(bitAnd(bitShiftRight(c, 32), 0xffffffff)), ':', toString(bitAnd(c, 0xffffffff))), DstLargeCommunities) AS DstLargeCommunities
FROM flows
WHERE TimeReceived=(SELECT MAX(TimeReceived) FROM flows)
LIMIT 1`)).
		Return(mockRows, nil)
	mockRows.EXPECT().Next().Return(true)
	mockRows.EXPECT().Close()
	mockRows.EXPECT().Columns().Return([]string{
		"TimeReceived", "SamplingRate",
		"SrcAddr", "SrcCountry",
		"InIfName", "InIfBoundary", "InIfSpeed",
	}).AnyTimes()

	colTimeReceived := mocks.NewMockColumnType(ctrl)
	colSamplingRate := mocks.NewMockColumnType(ctrl)
	colSrcAddr := mocks.NewMockColumnType(ctrl)
	colSrcCountry := mocks.NewMockColumnType(ctrl)
	colInIfName := mocks.NewMockColumnType(ctrl)
	colInIfBoundary := mocks.NewMockColumnType(ctrl)
	colInIfSpeed := mocks.NewMockColumnType(ctrl)
	colTimeReceived.EXPECT().ScanType().Return(reflect.TypeFor[time.Time]())
	colSamplingRate.EXPECT().ScanType().Return(reflect.TypeFor[uint64]())
	colSrcAddr.EXPECT().ScanType().Return(reflect.TypeFor[net.IP]())
	colSrcCountry.EXPECT().ScanType().Return(reflect.TypeFor[string]())
	colInIfName.EXPECT().ScanType().Return(reflect.TypeFor[string]())
	colInIfBoundary.EXPECT().ScanType().Return(reflect.TypeFor[string]())
	colInIfSpeed.EXPECT().ScanType().Return(reflect.TypeFor[uint32]())
	mockRows.EXPECT().ColumnTypes().Return([]driver.ColumnType{
		colTimeReceived,
		colSamplingRate,
		colSrcAddr,
		colSrcCountry,
		colInIfName,
		colInIfBoundary,
		colInIfSpeed,
	}).AnyTimes()

	mockRows.EXPECT().Scan(gomock.Any()).
		DoAndReturn(func(args ...any) any {
			arg0 := args[0].(*time.Time)
			*arg0 = time.Date(2022, 4, 4, 8, 36, 11, 10, time.UTC)
			arg1 := args[1].(*uint64)
			*arg1 = uint64(10000)
			arg2 := args[2].(*net.IP)
			*arg2 = net.ParseIP("2001:db8::22")
			arg3 := args[3].(*string)
			*arg3 = "FR"
			arg4 := args[4].(*string)
			*arg4 = "Hu0/0/1/10"
			arg5 := args[5].(*string)
			*arg5 = "external"
			arg6 := args[6].(*uint32)
			*arg6 = uint32(100000)
			return nil
		})

	helpers.TestHTTPEndpoints(t, h.LocalAddr(), helpers.HTTPEndpointCases{
		{
			URL: "/api/v0/console/widget/flow-last",
			JSONOutput: helpers.M{
				"InIfBoundary": "external",
				"InIfName":     "Hu0/0/1/10",
				"InIfSpeed":    100000,
				"SamplingRate": 10000,
				"SrcAddr":      "2001:db8::22",
				"SrcCountry":   "FR",
				"TimeReceived": "2022-04-04T08:36:11.00000001Z",
			},
		},
	})
}

func TestFlowRate(t *testing.T) {
	_, h, mockConn := NewMock(t, DefaultConfiguration())

	ctrl := gomock.NewController(t)
	mockRow := mocks.NewMockRow(ctrl)
	mockRow.EXPECT().Scan(gomock.Any()).SetArg(0, float64(100.1)).Return(nil)
	mockConn.EXPECT().
		QueryRow(gomock.Any(),
			`SELECT COUNT(*)/300 AS rate FROM flows WHERE TimeReceived > date_sub(minute, 5, now())`).
		Return(mockRow)

	helpers.TestHTTPEndpoints(t, h.LocalAddr(), helpers.HTTPEndpointCases{
		{
			URL: "/api/v0/console/widget/flow-rate",
			JSONOutput: helpers.M{
				"period": "second",
				"rate":   100.1,
			},
		},
	})
}

func TestWidgetExporters(t *testing.T) {
	_, h, mockConn := NewMock(t, DefaultConfiguration())

	expected := []struct {
		ExporterName string
	}{
		{"exporter1"},
		{"exporter2"},
		{"exporter3"},
	}
	mockConn.EXPECT().
		Select(gomock.Any(), gomock.Any(),
			`SELECT ExporterName FROM exporters GROUP BY ExporterName ORDER BY ExporterName`).
		SetArg(1, expected).
		Return(nil)

	helpers.TestHTTPEndpoints(t, h.LocalAddr(), helpers.HTTPEndpointCases{
		{
			URL: "/api/v0/console/widget/exporters",
			JSONOutput: helpers.M{
				"exporters": []string{
					"exporter1",
					"exporter2",
					"exporter3",
				},
			},
		},
	})
}

func TestWidgetTop(t *testing.T) {
	_, h, mockConn := NewMock(t, DefaultConfiguration())

	gomock.InOrder(
		// The first query is pinned, the others only differ by the selector and
		// the grouping.
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), sb.SQLMatcher(t, `
WITH
 (SELECT SUM(Bytes*SamplingRate) FROM flows WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC') AND InIfBoundary = 'external') AS Total
SELECT
 if(empty(concat(dictGetOrDefault('default.protocols', 'name', Proto, '???'), '/', toString(SrcPort))),'Unknown',concat(dictGetOrDefault('default.protocols', 'name', Proto, '???'), '/', toString(SrcPort))) AS Name,
 SUM(Bytes*SamplingRate) / Total * 100 AS Percent
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND InIfBoundary = 'external'
GROUP BY Proto, SrcPort
ORDER BY Percent DESC
LIMIT 5`)).Return(nil).
			SetArg(1, []topResult{
				{"TCP/443", float64(51)},
				{"UDP/443", float64(20)},
				{"TCP/80", float64(18)},
			}),
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).
			SetArg(1, []topResult{
				{"TCP", float64(75)},
				{"UDP", float64(24)},
				{"ESP", float64(1)},
			}),
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).
			SetArg(1, []topResult{
				{"exporter1", float64(20)},
				{"exporter3", float64(10)},
				{"exporter5", float64(3)},
			}),
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).
			SetArg(1, []topResult{
				{"2906: Netflix", float64(12)},
				{"36040: Youtube", float64(10)},
				{"20940: Akamai", float64(9)},
			}),
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).
			SetArg(1, []topResult{
				{"TCP/443", float64(80)},
				{"TCP/80", float64(18)},
			}),
	)

	helpers.TestHTTPEndpointsWithFakeTime(t, h.APIRouter, helpers.HTTPEndpointCases{
		{
			URL: "/api/v0/console/widget/top/src-port",
			JSONOutput: helpers.M{
				"top": []helpers.M{
					{"name": "TCP/443", "percent": 51},
					{"name": "UDP/443", "percent": 20},
					{"name": "TCP/80", "percent": 18},
				},
			},
		}, {
			URL: "/api/v0/console/widget/top/protocol",
			JSONOutput: helpers.M{
				"top": []helpers.M{
					{"name": "TCP", "percent": 75},
					{"name": "UDP", "percent": 24},
					{"name": "ESP", "percent": 1},
				},
			},
		}, {
			URL: "/api/v0/console/widget/top/exporter",
			JSONOutput: helpers.M{
				"top": []helpers.M{
					{"name": "exporter1", "percent": 20},
					{"name": "exporter3", "percent": 10},
					{"name": "exporter5", "percent": 3},
				},
			},
		}, {
			URL: "/api/v0/console/widget/top/src-as",
			JSONOutput: helpers.M{
				"top": []helpers.M{
					{"name": "2906: Netflix", "percent": 12},
					{"name": "36040: Youtube", "percent": 10},
					{"name": "20940: Akamai", "percent": 9},
				},
			},
		}, {
			URL: "/api/v0/console/widget/top/dst-port",
			JSONOutput: helpers.M{
				"top": []helpers.M{
					{"name": "TCP/443", "percent": 80},
					{"name": "TCP/80", "percent": 18},
				},
			},
		}, {
			URL:        "/api/v0/console/widget/top/notexist",
			StatusCode: 400,
			JSONOutput: helpers.M{
				"message": "Notexist does not belong to HomepageTopWidget values",
			},
		},
	})
}

// TestWidgetTopFilter checks the configured filter is used and that its
// direction is reversed for the widgets about the destination.
func TestWidgetTopFilter(t *testing.T) {
	config := DefaultConfiguration()
	config.HomepageTopWidgetsFilter = query.NewFilter("SrcPort != 655")
	_, h, mockConn := NewMock(t, config)

	gomock.InOrder(
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), sb.SQLMatcher(t, `
WITH
 (SELECT SUM(Bytes*SamplingRate) FROM flows WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC') AND SrcPort != 655) AS Total
SELECT
 if(empty(concat(toString(SrcAS), ': ', dictGetOrDefault('default.asns', 'name', SrcAS, '???'))),'Unknown',concat(toString(SrcAS), ': ', dictGetOrDefault('default.asns', 'name', SrcAS, '???'))) AS Name,
 SUM(Bytes*SamplingRate) / Total * 100 AS Percent
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND SrcPort != 655
GROUP BY SrcAS
ORDER BY Percent DESC
LIMIT 5`)).Return(nil).
			SetArg(1, []topResult{{"2906: Netflix", float64(12)}}),
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), sb.SQLMatcher(t, `
WITH
 (SELECT SUM(Bytes*SamplingRate) FROM flows WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC') AND DstPort != 655) AS Total
SELECT
 if(empty(concat(toString(DstAS), ': ', dictGetOrDefault('default.asns', 'name', DstAS, '???'))),'Unknown',concat(toString(DstAS), ': ', dictGetOrDefault('default.asns', 'name', DstAS, '???'))) AS Name,
 SUM(Bytes*SamplingRate) / Total * 100 AS Percent
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND DstPort != 655
GROUP BY DstAS
ORDER BY Percent DESC
LIMIT 5`)).Return(nil).
			SetArg(1, []topResult{{"2906: Netflix", float64(15)}}),
		// A widget without a direction keeps the filter as it is written.
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), sb.SQLMatcher(t, `
WITH
 (SELECT SUM(Bytes*SamplingRate) FROM flows WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC') AND SrcPort != 655) AS Total
SELECT
 if(empty(dictGetOrDefault('default.protocols', 'name', Proto, '???')),'Unknown',dictGetOrDefault('default.protocols', 'name', Proto, '???')) AS Name,
 SUM(Bytes*SamplingRate) / Total * 100 AS Percent
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 23:55:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND SrcPort != 655
GROUP BY Proto
ORDER BY Percent DESC
LIMIT 5`)).Return(nil).
			SetArg(1, []topResult{{"TCP", float64(75)}}),
	)

	helpers.TestHTTPEndpointsWithFakeTime(t, h.APIRouter, helpers.HTTPEndpointCases{
		{
			URL: "/api/v0/console/widget/top/src-as",
			JSONOutput: helpers.M{
				"top": []helpers.M{{"name": "2906: Netflix", "percent": 12}},
			},
		}, {
			URL: "/api/v0/console/widget/top/dst-as",
			JSONOutput: helpers.M{
				"top": []helpers.M{{"name": "2906: Netflix", "percent": 15}},
			},
		}, {
			URL: "/api/v0/console/widget/top/protocol",
			JSONOutput: helpers.M{
				"top": []helpers.M{{"name": "TCP", "percent": 75}},
			},
		},
	})
}

func TestWidgetGraph(t *testing.T) {
	testcases := []struct {
		config Configuration
		query  string
	}{
		{
			config: DefaultConfiguration(),
			query: `
SELECT
 toStartOfInterval(TimeReceived + INTERVAL 432 second, INTERVAL 432 second) - INTERVAL 432 second AS Time,
 SUM(Bytes*SamplingRate*8/432)/1000/1000/1000 AS Gbps
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 00:00:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND InIfBoundary = 'external'
GROUP BY Time
ORDER BY Time WITH FILL
 FROM toDateTime('1999-12-31 00:00:00', 'UTC')
 TO toDateTime('2000-01-01 00:00:00', 'UTC') + INTERVAL 1 second
 STEP 432`,
		},
		{
			config: func() Configuration {
				c := DefaultConfiguration()
				c.HomepageGraphFilter = query.NewFilter("")
				return c
			}(),
			query: `
SELECT
 toStartOfInterval(TimeReceived + INTERVAL 432 second, INTERVAL 432 second) - INTERVAL 432 second AS Time,
 SUM(Bytes*SamplingRate*8/432)/1000/1000/1000 AS Gbps
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 00:00:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')

GROUP BY Time
ORDER BY Time WITH FILL
 FROM toDateTime('1999-12-31 00:00:00', 'UTC')
 TO toDateTime('2000-01-01 00:00:00', 'UTC') + INTERVAL 1 second
 STEP 432`,
		},
		{
			config: func() Configuration {
				c := DefaultConfiguration()
				c.HomepageGraphFilter = query.NewFilter("OutIfBoundary = external")
				return c
			}(),
			query: `
SELECT
 toStartOfInterval(TimeReceived + INTERVAL 432 second, INTERVAL 432 second) - INTERVAL 432 second AS Time,
 SUM(Bytes*SamplingRate*8/432)/1000/1000/1000 AS Gbps
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 00:00:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND OutIfBoundary = 'external'
GROUP BY Time
ORDER BY Time WITH FILL
 FROM toDateTime('1999-12-31 00:00:00', 'UTC')
 TO toDateTime('2000-01-01 00:00:00', 'UTC') + INTERVAL 1 second
 STEP 432`,
		},
		{
			// Braces in the operator-provided filter are passed through as-is.
			config: func() Configuration {
				c := DefaultConfiguration()
				c.HomepageGraphFilter = query.NewFilter("InIfDescription != '{{ hello }}'")
				return c
			}(),
			query: `
SELECT
 toStartOfInterval(TimeReceived + INTERVAL 432 second, INTERVAL 432 second) - INTERVAL 432 second AS Time,
 SUM(Bytes*SamplingRate*8/432)/1000/1000/1000 AS Gbps
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 00:00:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND InIfDescription != '{{ hello }}'
GROUP BY Time
ORDER BY Time WITH FILL
 FROM toDateTime('1999-12-31 00:00:00', 'UTC')
 TO toDateTime('2000-01-01 00:00:00', 'UTC') + INTERVAL 1 second
 STEP 432`,
		},
		{
			// The start is not a multiple of the interval.
			config: func() Configuration {
				c := DefaultConfiguration()
				c.HomepageGraphTimeRange = 7 * time.Hour
				return c
			}(),
			query: `
SELECT
 toStartOfInterval(TimeReceived + INTERVAL 72 second, INTERVAL 126 second) - INTERVAL 72 second AS Time,
 SUM(Bytes*SamplingRate*8/126)/1000/1000/1000 AS Gbps
FROM flows
WHERE TimeReceived BETWEEN toDateTime('1999-12-31 17:00:00', 'UTC') AND toDateTime('2000-01-01 00:00:00', 'UTC')
AND InIfBoundary = 'external'
GROUP BY Time
ORDER BY Time WITH FILL
 FROM toDateTime('1999-12-31 17:00:00', 'UTC')
 TO toDateTime('2000-01-01 00:00:00', 'UTC') + INTERVAL 1 second
 STEP 126`,
		},
	}
	for _, tcase := range testcases {
		_, h, mockConn := NewMock(t, tcase.config)

		base := time.Date(1999, time.December, 31, 0, 0, 0, 0, time.UTC)
		expected := []struct {
			Time time.Time `json:"t"`
			Gbps float64   `json:"gbps"`
		}{
			{base, 25.3},
			{base.Add(time.Minute), 27.8},
			{base.Add(2 * time.Minute), 26.4},
			{base.Add(3 * time.Minute), 29.2},
			{base.Add(4 * time.Minute), 0},
			{base.Add(5 * time.Minute), 24.7},
		}
		mockConn.EXPECT().
			Select(gomock.Any(), gomock.Any(), sb.SQLMatcher(t, tcase.query)).
			SetArg(1, expected).
			Return(nil)

		helpers.TestHTTPEndpointsWithFakeTime(t, h.APIRouter, helpers.HTTPEndpointCases{
			{
				URL: "/api/v0/console/widget/graph",
				JSONOutput: helpers.M{
					"data": []helpers.M{
						{"t": "1999-12-31T00:00:00Z", "gbps": 25.3},
						{"t": "1999-12-31T00:01:00Z", "gbps": 27.8},
						{"t": "1999-12-31T00:02:00Z", "gbps": 26.4},
						{"t": "1999-12-31T00:03:00Z", "gbps": 29.2},
						{"t": "1999-12-31T00:04:00Z", "gbps": 0},
						{"t": "1999-12-31T00:05:00Z", "gbps": 24.7},
					},
				},
			},
		})
	}
}
