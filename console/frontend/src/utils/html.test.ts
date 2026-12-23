// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

import { describe, expect, it } from "vitest";
import { html, trustedHTML } from "./html";

describe("html", () => {
  it("escapes values", () => {
    const name = `<img src=x onerror="alert('x')">&`;
    expect(html`<td>${name}</td>`.value).toBe(
      "<td>&lt;img src=x onerror=&quot;alert(&#39;x&#39;)&quot;&gt;&amp;</td>",
    );
  });

  it("keeps trusted and nested HTML", () => {
    const inner = html`<b>${"<i>"}</b>`;
    expect(html`${trustedHTML("<span></span>")}${inner}`.value).toBe(
      "<span></span><b>&lt;i&gt;</b>",
    );
  });

  it("renders arrays and empty values", () => {
    const rows = ["<a>", "b"].map((v) => html`<i>${v}</i>`);
    expect(html`${rows}${undefined}`.value).toBe("<i>&lt;a&gt;</i><i>b</i>");
  });
});
