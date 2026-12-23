<!-- SPDX-FileCopyrightText: 2022 Free Mobile -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

<template>
  <v-chart
    ref="chartComponent"
    :option="option"
    :update-options="{ notMerge: true }"
    @brush-end="updateTimeRange"
    @click="selectSerie"
  />
</template>

<script lang="ts" setup>
import { inject, computed, toRef } from "vue";
import {
  formatXps,
  dataColor,
  dataColorGrey,
  html,
  tooltipFormatter,
  tooltipMarker,
} from "@/utils";
import { ThemeKey } from "@/components/ThemeProvider.vue";
import type { GraphLineHandlerResult } from ".";
import type { RowSelection } from "./RowActionsMenu.vue";
import { uniqWith, isEqual, findIndex } from "lodash-es";
import type { TooltipCallbackDataParams } from "echarts/types/src/component/tooltip/TooltipView.d.ts";
import type { LineSeriesOption } from "echarts/charts";
import VChart from "vue-echarts";
import {
  useTimeSeriesGraph,
  graphic,
  rowName,
  seriesId,
  type ECOption,
} from "./useTimeSeriesGraph";

const props = defineProps<{
  data: GraphLineHandlerResult;
  highlight: number | null;
  hiddenSeries?: number[];
}>();
const isHidden = (idx: number) => !!props.hiddenSeries?.includes(idx);
const emit = defineEmits<{
  "update:timeRange": [range: [Date, Date]];
  select: [selection: RowSelection];
}>();

const { isDark } = inject(ThemeKey)!;

// Series IDs are "row-<index>", as some rows do not get a series.
const rowIndex = (seriesIndex: number | undefined) => {
  const series = graph.value.series as LineSeriesOption[] | undefined;
  const id = String(series?.[seriesIndex ?? -1]?.id ?? "");
  return Number(id.replace(/^row-/, "") || NaN);
};

const selectSerie = (params: unknown) => {
  const { seriesIndex, event } = params as {
    seriesIndex?: number;
    event?: { event: MouseEvent };
  };
  const idx = rowIndex(seriesIndex);
  const data = props.data;
  if (!event || isNaN(idx) || !data.rows[idx]) return;
  // The previous period and the "Other" rows cannot be filtered on.
  const axis = data.axis[idx];
  const values = data.rows[idx];
  if (![1, 2].includes(axis) || values.length === 0) return;
  if (values.includes("Other")) return;
  // The filter applies to the forward direction, even for the reverse axis.
  emit("select", {
    dimensions: data.dimensions,
    values,
    x: event.event.clientX,
    y: event.event.clientY,
  });
};

const graph = computed((): ECOption => {
  const theme = isDark.value ? "dark" : "light";
  const data = props.data;
  if (!data) return {};
  const source: [string, ...number[]][] = data.t
    .map((t, timeIdx) => {
      let result: [string, ...number[]] = [
        t,
        ...data.points.map(
          // Unfortunately, eCharts does not seem to make it easy
          // to inverse an axis and put the result below. Therefore,
          // we use negative values for the second axis.
          (row, rowIdx) => row[timeIdx] * (data.axis[rowIdx] % 2 ? 1 : -1),
        ),
      ];
      if (data.graphType === "stacked100") {
        // Normalize values between 0 and 1 (or -1 and 0), without the
        // hidden series.
        const [, ...all] = result;
        const values = all.map((v, idx) => (isHidden(idx) ? 0 : v));
        const positiveSum = values.reduce(
          (prev, cur) => (cur > 0 ? prev + cur : prev),
          0,
        );
        const negativeSum = values.reduce(
          (prev, cur) => (cur < 0 ? prev + cur : prev),
          0,
        );
        result = [
          t,
          ...values.map((v) =>
            v > 0 && positiveSum > 0
              ? v / positiveSum
              : v < 0 && negativeSum < 0
                ? -v / negativeSum
                : v,
          ),
        ];
      }
      return result;
    })
    .slice(0, -1); // trim last point
  const dataset = {
      sourceHeader: false,
      dimensions: ["time", ...data.rows.map(rowName)],
      source,
    },
    xAxis: ECOption["xAxis"] = {
      type: "time",
      min: data.start,
      max: data.end,
    },
    yAxis: ECOption["yAxis"] = {
      type: "value",
      min: data.bidirectional
        ? data.graphType === "stacked100"
          ? -1
          : undefined
        : 0,
      max: data.graphType === "stacked100" ? 1 : undefined,
      axisLabel: {
        formatter:
          data.graphType === "stacked100"
            ? (v: number) => (v * 100).toFixed(0)
            : ["inl2%", "outl2%"].includes(data.units)
              ? (v: number) => v.toFixed(0)
              : formatXps,
      },
      axisPointer: {
        label: {
          formatter:
            data.graphType === "stacked100"
              ? ({ value }) => ((value.valueOf() as number) * 100).toFixed(1)
              : ["inl2%", "outl2%"].includes(data.units)
                ? ({ value }) => (value.valueOf() as number).toFixed(0)
                : ({ value }) => formatXps(value.valueOf() as number),
        },
      },
    },
    tooltip: ECOption["tooltip"] = {
      confine: true,
      trigger: "axis",
      axisPointer: {
        type: "cross",
        label: { backgroundColor: "#6a7985" },
      },
      backgroundColor: isDark.value ? "#222e" : "#eeee",
      textStyle: isDark.value ? { color: "#ddd" } : { color: "#222" },
      formatter: tooltipFormatter((params) => {
        // We will use a custom formatter, notably to handle bidirectional tooltips.
        if (!Array.isArray(params) || params.length === 0) return html``;

        const table: {
          key: string;
          seriesName: string;
          marker: (typeof params)[0]["marker"];
          up: number;
          down: number;
        }[] = [];
        (params as TooltipCallbackDataParams[]).forEach((param) => {
          const row = rowIndex(param.seriesIndex);
          if (isNaN(row)) return;
          const axis = data.axis[row];
          const seriesName = [1, 2].includes(axis)
            ? param.seriesName
            : data["axis-names"][axis];
          if (!seriesName) return;
          const key = `${Math.floor((axis - 1) / 2)}-${seriesName}`;
          let idx = findIndex(table, (r) => r.key === key);
          if (idx === -1) {
            table.push({
              key,
              seriesName,
              marker: param.marker,
              up: 0,
              down: 0,
            });
            idx = table.length - 1;
          }
          // We need to find the origin value in data.points, notably when using
          // stacked100.
          const val = data.points[row][param.dataIndex];
          if (axis % 2 == 1) table[idx].up = val;
          else table[idx].down = val;
        });
        const rows = table.map(
          (row) =>
            html`<tr>
              <td>${tooltipMarker(row.marker)} ${row.seriesName}</td>
              <td class="pl-2">
                ${data.bidirectional ? "↑" : ""}<b>${formatXps(row.up)}</b>
              </td>
              ${data.bidirectional ? html`<td class="pl-2">↓<b>${formatXps(row.down)}</b></td>` : ""}
            </tr>`,
        );
        const label = (params as TooltipCallbackDataParams[])[0].axisValueLabel;
        return html`${label}
          <table>
            ${rows}
          </table>`;
      }),
    };

  // Lines and stacked areas
  if (
    data.graphType === "stacked" ||
    data.graphType === "stacked100" ||
    data.graphType === "lines"
  ) {
    const uniqRows = uniqWith(data.rows, isEqual),
      uniqRowIndex = (row: string[]) =>
        findIndex(uniqRows, (orow) => isEqual(row, orow));

    return {
      grid: {
        left: 60,
        top: 20,
        right: "1%",
        bottom: 20,
      },
      xAxis,
      yAxis,
      dataset,
      tooltip,
      series: data.rows
        .map((row, idx) => {
          const isOther = row.some((name) => name === "Other"),
            color = isOther ? dataColorGrey : dataColor;
          if ((data.graphType === "lines" && isOther) || isHidden(idx)) {
            return undefined;
          }
          let serie: LineSeriesOption = {
            id: seriesId(idx),
            type: "line",
            symbol: "none",
            triggerLineEvent: true,
            itemStyle: {
              color: color(uniqRowIndex(row), false, theme),
            },
            lineStyle: {
              color: color(uniqRowIndex(row), false, theme),
              width: 2,
            },
            emphasis: {
              focus: "series",
            },
            encode: {
              x: 0,
              y: idx + 1,
              seriesName: idx + 1,
              seriesId: idx + 1,
            },
          };
          if ([3, 4].includes(data.axis[idx])) {
            serie = {
              ...serie,
              itemStyle: {
                color: dataColorGrey(1, false, theme),
              },
              lineStyle: {
                color: dataColorGrey(1, false, theme),
                shadowColor: "#000",
                shadowOffsetX: 1,
                shadowOffsetY: 1,
                shadowBlur: 2,
                width: 2,
                type: "dashed",
              },
            };
          }
          if (
            (data.graphType === "stacked" || data.graphType === "stacked100") &&
            [1, 2].includes(data.axis[idx])
          ) {
            serie = {
              ...serie,
              stack: data.axis[idx].toString(),
              lineStyle:
                idx == data.rows.length - 1 ||
                data.axis[idx] != data.axis[idx + 1]
                  ? {
                      color: isDark.value ? "#ddd" : "#111",
                      width: 1.5,
                    }
                  : {
                      color: color(uniqRowIndex(row), false, theme),
                      width: 1,
                    },
              areaStyle: {
                opacity: 0.95,
                color: new graphic.LinearGradient(0, 0, 0, 1, [
                  {
                    offset: 0,
                    color: color(uniqRowIndex(row), false, theme),
                  },
                  {
                    offset: 1,
                    color: color(uniqRowIndex(row), true, theme),
                  },
                ]),
              },
            };
          }
          return serie;
        })
        .filter((s): s is LineSeriesOption => !!s),
    };
  }
  if (data.graphType === "grid") {
    const uniqRows = uniqWith(data.rows, isEqual).filter((row) =>
        row.some((name) => name !== "Other"),
      ),
      uniqRowIndex = (row: string[]) =>
        findIndex(uniqRows, (orow) => isEqual(row, orow)),
      // Each visible row gets a cell, while colors stay attached to rows.
      cells = uniqRows.filter((row) =>
        data.rows.some((orow, idx) => !isHidden(idx) && isEqual(row, orow)),
      ),
      cellIndex = (row: string[]) =>
        findIndex(cells, (orow) => isEqual(row, orow)),
      otherIndexes = data.rows
        .map((row, idx) => (row.some((name) => name === "Other") ? idx : -1))
        .filter((idx) => idx >= 0),
      somethingY = (fn: (...n: number[]) => number) =>
        fn(
          ...dataset.source.map((row) => {
            const [, ...cdr] = row;
            return fn(
              ...cdr.filter((_, idx) => !otherIndexes.includes(idx + 1)),
            );
          }),
        ),
      maxY = somethingY(Math.max),
      minY = somethingY(Math.min);
    let rowNumber = Math.ceil(Math.sqrt(cells.length));
    const colNumber = rowNumber;
    if ((rowNumber - 1) * colNumber >= cells.length) {
      rowNumber--;
    }
    const positions = cells.map((_, idx) => ({
      left: ((idx % colNumber) / colNumber) * 100,
      top: (Math.floor(idx / colNumber) / rowNumber) * 100,
      width: (1 / colNumber) * 100,
      height: (1 / rowNumber) * 100,
    }));
    return {
      title: cells.map((row, idx) => ({
        textAlign: "left",
        textStyle: {
          fontSize: 12,
          fontWeight: "bold",
          textBorderWidth: 1,
          textBorderColor: isDark.value ? "#000a" : "#fffa",
        },
        text: dataset.dimensions[
          findIndex(data.rows, (orow) => isEqual(row, orow)) + 1
        ],
        bottom: 100 - positions[idx].top - positions[idx].height - 0.5 + "%",
        left: positions[idx].left + 0.25 + "%",
      })),
      grid: cells.map((_, idx) => ({
        show: true,
        borderWidth: 0,
        left: positions[idx].left + 0.25 + "%",
        top: positions[idx].top + 0.25 + "%",
        width: positions[idx].width - 0.5 + "%",
        height: positions[idx].height - 0.5 + "%",
      })),
      xAxis: cells.map((_, idx) => ({
        ...xAxis,
        gridIndex: idx,
        show: false,
      })),
      yAxis: cells.map((_, idx) => ({
        ...yAxis,
        max: maxY,
        min: data.bidirectional ? minY : 0,
        gridIndex: idx,
        show: false,
      })),
      dataset,
      series: data.rows
        .map((row, idx) => {
          const serie: LineSeriesOption = {
            id: seriesId(idx),
            type: "line",
            symbol: "none",
            triggerLineEvent: true,
            xAxisIndex: cellIndex(row),
            yAxisIndex: cellIndex(row),
            itemStyle: {
              color: dataColor(uniqRowIndex(row), false, theme),
            },
            areaStyle: {
              opacity: 0.95,
              color: new graphic.LinearGradient(0, 0, 0, 1, [
                {
                  offset: 0,
                  color: dataColor(uniqRowIndex(row), false, theme),
                },
                {
                  offset: 1,
                  color: dataColor(uniqRowIndex(row), true, theme),
                },
              ]),
            },
            emphasis: {
              focus: "series",
            },
            encode: {
              x: 0,
              y: idx + 1,
              seriesName: idx + 1,
              seriesId: idx + 1,
            },
          };
          return serie;
        })
        .filter((s, idx) => s.xAxisIndex! >= 0 && !isHidden(idx)),
    };
  }
  return {};
});

const { chartComponent, option, updateTimeRange } = useTimeSeriesGraph(
  graph,
  emit,
  toRef(props, "highlight"),
  toRef(props, "data"),
);
</script>
