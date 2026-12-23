// SPDX-FileCopyrightText: 2026 Free Mobile
// SPDX-License-Identifier: AGPL-3.0-only

// HTML fragment that is safe to insert in a page.
export class SafeHTML {
  constructor(readonly value: string) {}
}

// Mark a string as trusted HTML. Never use it for values from the network or
// from the user.
export function trustedHTML(value: string) {
  return new SafeHTML(value);
}

const entities: Record<string, string> = {
  "&": "&amp;",
  "<": "&lt;",
  ">": "&gt;",
  '"': "&quot;",
  "'": "&#39;",
};

type HTMLValue = SafeHTML | string | number | undefined | readonly HTMLValue[];

function render(value: HTMLValue): string {
  if (value instanceof SafeHTML) return value.value;
  if (typeof value === "object") return value.map(render).join("");
  return String(value ?? "").replace(/[&<>"']/g, (c) => entities[c]);
}

// Tagged template to build HTML. All values are escaped, except SafeHTML ones.
export function html(
  strings: TemplateStringsArray,
  ...values: readonly HTMLValue[]
) {
  return new SafeHTML(String.raw({ raw: strings }, ...values.map(render)));
}
