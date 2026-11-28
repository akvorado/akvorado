<!-- SPDX-FileCopyrightText: 2022 Free Mobile -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

<template>
  <div>
    <!-- Axis selection -->
    <div
      v-if="axes && axes.length > 1"
      class="border-b border-gray-200 text-center text-sm font-medium text-gray-500 dark:border-gray-700 dark:text-gray-400"
    >
      <ul class="flex flex-wrap">
        <li v-for="{ id: axis, name } in axes" :key="axis" class="mr-2">
          <button
            class="pointer-cursor inline-block rounded-t-lg border-b-2 border-transparent p-4 hover:border-gray-300 hover:text-gray-600 dark:hover:text-gray-300"
            :class="{
              'active border-blue-600 text-blue-600 dark:border-blue-500 dark:text-blue-500':
                displayedAxis === axis,
            }"
            :aria-current="displayedAxis === axis ? 'page' : undefined"
            @click="selectedAxis = axis"
          >
            {{ name }}
          </button>
        </li>
      </ul>
    </div>
    <!-- Table -->
    <div
      class="relative overflow-x-auto shadow-md dark:shadow-white/10 sm:rounded-lg"
    >
      <table
        v-if="table"
        class="w-full max-w-full text-left text-sm text-gray-700 dark:text-gray-200"
      >
        <thead class="bg-gray-50 text-xs uppercase dark:bg-gray-700">
          <tr>
            <th
              scope="col"
              :class="{
                'px-6 py-2': table.rows.some((r) => r.color || r.filterable),
              }"
            ></th>
            <th
              v-for="column in table.columns"
              :key="column.name"
              scope="col"
              class="px-6 py-2"
              :class="column.classNames"
            >
              {{ column.name }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="(row, index) in table.rows"
            :key="index"
            class="border-b border-gray-200 odd:bg-white even:bg-gray-50 dark:border-gray-700 dark:bg-gray-800 odd:dark:bg-gray-800 even:dark:bg-gray-700"
            @pointerenter="highlight(index)"
            @pointerleave="highlight(null)"
          >
            <th scope="row">
              <div
                v-if="row.color || row.filterable"
                class="flex items-center justify-end gap-1 px-6 py-2 font-medium"
              >
                <div
                  v-if="row.color"
                  class="w-5 cursor-pointer rounded"
                  :style="{
                    backgroundColor: row.color,
                    printColorAdjust: 'exact',
                  }"
                >
                  &nbsp;
                </div>
                <button
                  v-if="row.filterable"
                  type="button"
                  title="Filter on this row"
                  aria-haspopup="menu"
                  class="h-5 cursor-pointer rounded text-gray-400 hover:bg-gray-200 hover:text-gray-700 print:hidden dark:hover:bg-gray-600 dark:hover:text-gray-100"
                  @click="selectRow(row.dimensions, $event)"
                >
                  <DotsVerticalIcon class="h-5 w-5" aria-hidden="true" />
                </button>
              </div>
            </th>
            <td
              v-for="(value, idx) in row.values"
              :key="idx"
              class="px-6 py-2"
              :class="value.classNames"
            >
              {{ value.value }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { computed, inject, ref } from "vue";
import { DotsVerticalIcon } from "@heroicons/vue/solid";
import { uniqWith, isEqual, findIndex, takeWhile, toPairs } from "lodash-es";
import { formatXps, dataColor, dataColorGrey, reverseDimension } from "@/utils";
import { ThemeKey } from "@/components/ThemeProvider.vue";
import { ServerConfigKey } from "@/components/ServerConfigProvider.vue";
import type { GraphLineHandlerResult, GraphSankeyHandlerResult } from ".";
import type { RowSelection } from "./RowActionsMenu.vue";
const { isDark } = inject(ThemeKey)!;
const serverConfiguration = inject(ServerConfigKey)!;

const props = defineProps<{
  data: GraphLineHandlerResult | GraphSankeyHandlerResult | null;
}>();
const emit = defineEmits<{
  highlighted: [index: number | null];
  select: [selection: RowSelection];
}>();

const selectRow = (values: string[], event: MouseEvent) => {
  const { left, top, bottom } = (
    event.currentTarget as HTMLElement
  ).getBoundingClientRect();
  // The menu opens below the button, or above it in the lower half.
  const y = top > window.innerHeight / 2 ? top : bottom;
  // The reverse axis displays reversed dimensions, but the filter applies to
  // the forward direction.
  emit("select", {
    dimensions: props.data?.dimensions ?? [],
    values,
    x: left,
    y,
  });
};
// "Other" folds everything outside the top values: it cannot be expressed as a
// filter.
const isFilterable = (row: string[]) =>
  row.length > 0 && !row.includes("Other");

const highlight = (index: number | null) => {
  if (
    index === null ||
    props.data == null ||
    props.data.graphType == "sankey" ||
    props.data.graphType == "heatmap"
  ) {
    emit("highlighted", null);
    return;
  }
  // The index provided is the one in the filtered data. We want the original index.
  const axis = props.data.axis;
  const originalIndex = takeWhile(
    props.data.rows,
    (() => {
      let count = 0;
      return (_, idx) => axis[idx] != displayedAxis.value || count++ < index;
    })(),
  ).length;
  emit("highlighted", originalIndex);
};
const axes = computed(() => {
  if (!props.data) return null;
  return toPairs(props.data["axis-names"])
    .map(([k, v]) => ({ id: Number(k), name: v }))
    .filter(({ id }) => [1, 2].includes(id))
    .sort(({ id: id1 }, { id: id2 }) => id1 - id2);
});
const selectedAxis = ref(1);
const displayedAxis = computed(() => {
  if (!axes.value) return null;
  return axes.value.some((axis) => axis.id === selectedAxis.value)
    ? selectedAxis.value
    : 1;
});
// The reverse axis groups on the opposite dimensions: SrcAS becomes DstAS and
// so on.
const dimensions = computed(() => {
  const selected = props.data?.dimensions ?? [];
  if (displayedAxis.value !== 2) return selected;
  const known = serverConfiguration.value?.dimensions ?? [];
  return selected.map((dimension) => reverseDimension(dimension, known));
});
const table = computed(
  (): {
    columns: { name: string; classNames?: string }[];
    rows: {
      values: { value: string; classNames?: string }[];
      dimensions: string[];
      filterable: boolean;
      color?: string;
    }[];
  } | null => {
    const theme = isDark.value ? "dark" : "light";
    const data = props.data;
    if (data === null) return null;
    const unit = ["inl2%", "outl2%"].includes(data.units)
      ? "%"
      : data.units.slice(-3);
    const formatValue = (v: number): string =>
      unit === "%" ? `${v.toFixed(0)}%` : `${formatXps(v)}${unit}`;
    const isBps = data.units.endsWith("bps");
    const totalUnit = isBps ? "B" : data.units.endsWith("pps") ? "p" : "f";
    const formatTotal = (v: number): string =>
      `${formatXps(isBps ? v / 8 : v)}${totalUnit}`;
    if (
      data.graphType === "stacked" ||
      data.graphType === "stacked100" ||
      data.graphType === "lines" ||
      data.graphType === "grid" ||
      data.graphType === "heatmap"
    ) {
      const uniqRows = uniqWith(data.rows, isEqual),
        uniqRowIndex = (row: string[]) =>
          findIndex(uniqRows, (orow) => isEqual(row, orow));
      return {
        columns: [
          // Dimensions
          ...dimensions.value.map((col) => ({
            name: col.replace(/([a-z])([A-Z])/g, "$1 $2"),
          })),
          // Stats
          { name: "Min", classNames: "text-right" },
          { name: "Max", classNames: "text-right" },
          { name: "Last", classNames: "text-right" },
          { name: "Average", classNames: "text-right" },
          { name: "~95th", classNames: "text-right" },
          ...(data.total ? [{ name: "Total", classNames: "text-right" }] : []),
        ],
        rows:
          data.rows
            .map((row, idx) => {
              const color = row.some((name) => name === "Other")
                ? dataColorGrey
                : dataColor;
              return {
                dimensions: row,
                filterable: isFilterable(row),
                values: [
                  // Dimensions
                  ...row.map((r) => ({ value: r })),
                  // Stats
                  ...[
                    data.min[idx],
                    data.max[idx],
                    data.last[idx],
                    data.average[idx],
                    data["95th"][idx],
                  ].map((d) => ({
                    value: formatValue(d),
                    classNames: "text-right tabular-nums",
                  })),
                  ...(data.total
                    ? [
                        {
                          value: formatTotal(data.total[idx]),
                          classNames: "text-right tabular-nums",
                        },
                      ]
                    : []),
                ],
                color:
                  data.graphType === "heatmap"
                    ? undefined
                    : color(uniqRowIndex(row), false, theme),
              };
            })
            .filter((_, idx) => data.axis[idx] == displayedAxis.value) || [],
      };
    } else if (data.graphType === "sankey") {
      return {
        columns: [
          // Dimensions
          ...dimensions.value.map((col) => ({
            name: col.replace(/([a-z])([A-Z])/, "$1 $2"),
          })),
          // Average
          { name: "Average", classNames: "text-right" },
        ],
        rows: data.rows
          ?.map((row, idx) => ({
            dimensions: row,
            filterable: isFilterable(row),
            values: [
              // Dimensions
              ...row.map((r) => ({ value: r })),
              // Average
              {
                value: formatValue(data.xps[idx]),
                classNames: "text-right tabular-nums",
              },
            ],
          }))
          .filter((_, idx) => data.axis[idx] === displayedAxis.value),
      };
    }
    return null;
  },
);
</script>
