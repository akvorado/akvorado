// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

import type { TooltipComponentFormatterCallbackParams } from "echarts";
import { trustedHTML, type SafeHTML } from "./html.js";

// ECharts renders the string returned by a tooltip formatter as HTML. This
// wrapper only accepts SafeHTML, use it for all custom tooltip formatters.
export function tooltipFormatter(
  fn: (params: TooltipComponentFormatterCallbackParams) => SafeHTML,
) {
  return (params: TooltipComponentFormatterCallbackParams) => fn(params).value;
}

// Marker built by ECharts for a tooltip.
export function tooltipMarker(marker: unknown) {
  return trustedHTML(typeof marker === "string" ? marker : "");
}
