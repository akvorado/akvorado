// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { tooltipFormatter, tooltipMarker } from "./echarts";
import { html } from "./html";

describe("tooltipFormatter", () => {
  it("returns a string", () => {
    const formatter = tooltipFormatter(() => html`${"<x>"}`);
    expect(formatter([])).toBe("&lt;x&gt;");
  });
});

describe("tooltipMarker", () => {
  it("keeps string markers only", () => {
    expect(tooltipMarker("<span></span>").value).toBe("<span></span>");
    expect(tooltipMarker({ renderMode: "richText" }).value).toBe("");
  });
});
