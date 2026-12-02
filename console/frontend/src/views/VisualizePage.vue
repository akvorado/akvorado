<!-- SPDX-FileCopyrightText: 2022 Free Mobile -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

<template>
  <div class="flex h-full w-full flex-col lg:flex-row">
    <OptionsPanel
      :model-value="state"
      :loading="isFetching"
      class="print:hidden"
      @update:model-value="updateState"
      @cancel="canAbort && abort()"
    />
    <div class="grow overflow-y-auto">
      <LoadingOverlay :loading="isFetching && !autoQuery">
        <RequestSummary :request="request" />
        <div class="mx-4 my-2">
          <InfoBox v-if="errorMessage" kind="error">
            <strong>Unable to fetch data!&nbsp;</strong>{{ errorMessage }}
          </InfoBox>
          <InfoBox v-if="rowFilterError" kind="error">
            <strong>Unable to filter on this row!&nbsp;</strong
            >{{ rowFilterError }}
          </InfoBox>
          <ResizeRow
            :slider-width="10"
            :height="graphHeight"
            width="auto"
            slider-bg-color="#eee1"
            slider-bg-hover-color="#ccc3"
            class="break-inside-avoid-page"
          >
            <DataGraph
              :data="fetchedData"
              :highlight="highlightedSerie"
              :hidden-series="hiddenSeries"
              @select="(selection: RowSelection) => (selectedRow = selection)"
              @update:time-range="updateTimeRange"
            />
          </ResizeRow>
          <DataTable
            :data="fetchedData"
            class="my-2 break-inside-avoid-page"
            :hidden="hiddenSeries"
            @highlighted="(n) => (highlightedSerie = n)"
            @select="(selection) => (selectedRow = selection)"
            @toggle="toggleSerie"
          />
        </div>
      </LoadingOverlay>
      <RowActionsMenu
        :selection="selectedRow"
        @close="selectedRow = null"
        @include="filterRow(false)"
        @exclude="filterRow(true)"
        @show-by="(dimension) => filterRow(false, dimension)"
      />
    </div>
  </div>
</template>

<script lang="ts" setup>
import { ref, watch, computed } from "vue";
import { useFetch, type AfterFetchContext } from "@vueuse/core";
import { useRouter, useRoute } from "vue-router";
import { ResizeRow } from "vue-resizer";
import LZString from "lz-string";
import InfoBox from "@/components/InfoBox.vue";
import LoadingOverlay from "@/components/LoadingOverlay.vue";
import RequestSummary from "./VisualizePage/RequestSummary.vue";
import DataTable from "./VisualizePage/DataTable.vue";
import DataGraph from "./VisualizePage/DataGraph.vue";
import {
  default as RowActionsMenu,
  type RowSelection,
} from "./VisualizePage/RowActionsMenu.vue";
import {
  default as OptionsPanel,
  type ModelType,
} from "./VisualizePage/OptionsPanel.vue";
import type { GraphType } from "./VisualizePage/graphtypes";
import type {
  GraphSankeyHandlerInput,
  GraphLineHandlerInput,
  GraphSankeyHandlerOutput,
  GraphLineHandlerOutput,
  GraphSankeyHandlerResult,
  GraphLineHandlerResult,
} from "./VisualizePage";
import { isEqual, omit, pick } from "lodash-es";

const props = defineProps<{ routeState?: string }>();

const graphHeight = ref(500);
const highlightedSerie = ref<number | null>(null);

// Series hidden from the graph, by row index. They are kept while the rows do
// not change, notably when the graph is refreshed.
const hiddenSeries = ref<number[]>([]);
const toggleSerie = (index: number) => {
  const data = fetchedData.value;
  if (data === null) return;
  // Both directions of a row are toggled together (axes 1 and 2, or 3 and 4).
  const pair = (axis: number) => Math.ceil(axis / 2);
  const indexes = data.rows
    .map((_, idx) => idx)
    .filter(
      (idx) =>
        pair(data.axis[idx]) === pair(data.axis[index]) &&
        isEqual(data.rows[idx], data.rows[index]),
    );
  if (
    highlightedSerie.value !== null &&
    indexes.includes(highlightedSerie.value)
  )
    highlightedSerie.value = null;
  hiddenSeries.value = hiddenSeries.value.includes(index)
    ? hiddenSeries.value.filter((i) => !indexes.includes(i))
    : [...hiddenSeries.value, ...indexes];
};

const updateTimeRange = ([start, end]: [Date, Date]) => {
  if (state.value === null) return;
  autoQuery.value = false;
  state.value = {
    ...state.value,
    start: start.toISOString(),
    end: end.toISOString(),
    humanStart: start.toISOString(),
    humanEnd: end.toISOString(),
  };
};

// Actions on a row selected in the table or in the graph: add its values to
// the filter, optionally changing the dimensions, then query again.
const selectedRow = ref<RowSelection | null>(null);
const rowFilterError = ref("");
const filterRow = async (exclude: boolean, showBy?: string) => {
  const selection = selectedRow.value;
  selectedRow.value = null;
  if (state.value === null || selection === null) return;
  const current = state.value;
  rowFilterError.value = "";
  const response = await fetch("api/v0/console/filter/row", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      dimensions: selection.dimensions,
      values: selection.values,
      exclude,
      filter: current.filter,
      "truncate-v4": current["truncate-v4"],
      "truncate-v6": current["truncate-v6"],
    }),
  });
  const data = await response.json().catch(() => ({}));
  if (!response.ok) {
    rowFilterError.value =
      data.message ?? `Server returned an error: ${response.status}`;
    return;
  }
  if (state.value !== current) return;
  if (!showBy) {
    updateState({ ...current, filter: data.filter });
    return;
  }
  // The selected dimensions are replaced by the new one.
  const dimensions = [
    ...current.dimensions.filter(
      (dimension) => !selection.dimensions.includes(dimension),
    ),
    showBy,
  ];
  updateState({
    ...current,
    filter: data.filter,
    dimensions,
    graphType:
      current.graphType === "sankey" && dimensions.length < 2
        ? "stacked"
        : current.graphType,
  });
};

// Main state
const state = ref<ModelType>(null);
const autoQuery = ref(false);
const updateState = (value: ModelType, auto?: boolean) => {
  autoQuery.value = !!auto;
  state.value = value;
};

// Load data from URL
const route = useRoute();
const router = useRouter();
const statePrefixV1 = "v1-";
const unserializeState = (serialized: string): string | undefined => {
  if (serialized.startsWith(statePrefixV1)) {
    return LZString.decompressFromEncodedURIComponent(
      serialized.substring(statePrefixV1.length),
    );
  }
  // URL generated by the previous implementation
  return LZString.decompressFromBase64(serialized);
};
const decodeState = (serialized: string | undefined): ModelType => {
  try {
    if (!serialized) {
      console.debug("no state");
      return null;
    }
    const unserialized = unserializeState(serialized);
    if (!unserialized) {
      console.debug("empty state");
      return null;
    }
    return JSON.parse(unserialized);
  } catch (error) {
    console.error("cannot decode state:", error);
    return null;
  }
};
const encodeState = (state: ModelType) => {
  if (state === null) return "";
  const serialized = LZString.compressToEncodedURIComponent(
    JSON.stringify(state, Object.keys(state).sort()),
  );
  return statePrefixV1 + serialized;
};
watch(
  () => props.routeState,
  () => {
    const newState = decodeState(props.routeState);
    if (!isEqual(newState, state.value)) {
      autoQuery.value = false;
      state.value = newState;
    }
  },
  { immediate: true },
);
const encodedState = computed(() => encodeState(state.value));

// Fetch data
const fetchedData = ref<
  GraphLineHandlerResult | GraphSankeyHandlerResult | null
>(null);
watch(
  () => fetchedData.value?.rows,
  (rows, previous) => {
    if (!isEqual(rows, previous)) hiddenSeries.value = [];
  },
);
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const orderedJSONPayload = <T extends Record<string, any>>(input: T): T => {
  return Object.keys(input)
    .sort()
    .reduce(
      (o, k) => ((o[k] = input[k]), o),
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      {} as { [key: string]: any },
    ) as T;
};
const jsonPayload = computed(
  (): GraphSankeyHandlerInput | GraphLineHandlerInput | null => {
    if (state.value === null) return null;
    if (state.value.graphType === "sankey") {
      const input: GraphSankeyHandlerInput = {
        ...omit(state.value, [
          "graphType",
          "previousPeriod",
          "humanStart",
          "humanEnd",
        ]),
      };
      return orderedJSONPayload(input);
    } else {
      const input: GraphLineHandlerInput = {
        ...omit(state.value, [
          "graphType",
          "previousPeriod",
          "humanStart",
          "humanEnd",
        ]),
        points: state.value.graphType === "grid" ? 50 : 200,
        "previous-period": state.value.previousPeriod,
      };
      return orderedJSONPayload(input);
    }
  },
);
const request = ref<ModelType>(null); // Same as state, but once request is successful
const { data, execute, isFetching, aborted, abort, canAbort, error } = useFetch(
  "",
  {
    beforeFetch(ctx) {
      // Add the URL. Not a computed value as if we change both payload
      // and URL, the query will be triggered twice.
      const { cancel } = ctx;
      if (state.value === null) {
        cancel();
        return ctx;
      }
      const endpoint: Record<GraphType, string> = {
        stacked: "line",
        stacked100: "line",
        lines: "line",
        grid: "line",
        sankey: "sankey",
        heatmap: "line",
      };
      const url = endpoint[state.value.graphType];
      return {
        ...ctx,
        url: `api/v0/console/graph/${url}`,
      };
    },
    onFetchError(ctx) {
      const query = ctx.response?.headers.get("x-sql-query");
      if (query) {
        console.groupCollapsed("SQL query (with error)");
        console.info(query.replace(/ {2}( )*/g, "\n$1"));
        console.groupEnd();
      }
      return ctx;
    },
    async afterFetch(
      ctx: AfterFetchContext<GraphLineHandlerOutput | GraphSankeyHandlerOutput>,
    ) {
      // Update data. Not done in a computed value as we want to keep the
      // previous data in case of errors.
      const { data, response } = ctx;
      if (data === null || !state.value) return ctx;
      console.groupCollapsed("SQL query");
      console.info(
        response.headers.get("x-sql-query")?.replace(/ {2}( )*/g, "\n$1"),
      );
      console.groupEnd();
      if (state.value.graphType === "sankey") {
        fetchedData.value = {
          graphType: "sankey",
          ...(data as GraphSankeyHandlerOutput),
          ...pick(state.value, [
            "start",
            "end",
            "dimensions",
            "units",
            "bidirectional",
          ]),
        };
      } else {
        fetchedData.value = {
          graphType: state.value.graphType,
          ...(data as GraphLineHandlerOutput),
          ...pick(state.value, [
            "start",
            "end",
            "dimensions",
            "units",
            "bidirectional",
          ]),
        };
      }

      // Also update URL.
      const routeTarget = {
        name: "VisualizeWithState",
        params: { state: encodedState.value },
      };
      if (route.name !== "VisualizeWithState" || autoQuery.value) {
        await router.replace(routeTarget);
      } else {
        await router.push(routeTarget);
      }

      // Keep current payload for state
      request.value = state.value;

      return ctx;
    },
    immediate: false,
  },
)
  .post(jsonPayload, "json")
  .json<
    GraphLineHandlerOutput | GraphSankeyHandlerOutput | { message: string }
  >();
watch(jsonPayload, () => execute(), { immediate: true });

const errorMessage = computed(() => {
  if (!error.value || aborted.value) return "";
  if (data.value && "message" in data.value) return data.value.message;
  return `Server returned an error: ${error.value}`;
});
</script>
