import assert from "node:assert/strict";
import test from "node:test";

const { compactActionSelects, enhanceLayout, markScrollableTable, revealCurrentChip } = await import(
  "../../internal/ui/static/scripts/ui/layout.js"
);

function classList(attributes) {
  return {
    hasAttribute(key) { return attributes.has(key); },
    getAttribute(key) { return attributes.get(key) ?? null; },
    setAttribute(key, value) { attributes.set(key, String(value)); },
    removeAttribute(key) { attributes.delete(key); },
  };
}

function scrollState(extra = {}) {
  const classes = new Set();
  return {
    classList: {
      toggle(name, on) { if (on) classes.add(name); else classes.delete(name); },
      contains(name) { return classes.has(name); },
    },
    dataset: {},
    addEventListener() {},
    ...extra,
  };
}

test("revealCurrentChip centres the selected chip and clamps at the start", () => {
  let selectedLeft = 496;
  const selected = { getBoundingClientRect: () => ({ left: selectedLeft, width: 100 }) };
  const chips = {
    clientWidth: 300,
    scrollWidth: 900,
    scrollLeft: 0,
    querySelector: () => selected,
    getBoundingClientRect: () => ({ left: 76, width: 300 }),
  };
  revealCurrentChip(chips);
  assert.equal(chips.scrollLeft, 320);

  selectedLeft = 96;
  chips.scrollLeft = 0;
  revealCurrentChip(chips);
  assert.equal(chips.scrollLeft, 0);
});

test("revealCurrentChip leaves a row that already fits alone", () => {
  const chips = {
    clientWidth: 400,
    scrollWidth: 380,
    scrollLeft: 0,
    querySelector: () => ({ getBoundingClientRect: () => ({ left: 100, width: 80 }) }),
    getBoundingClientRect: () => ({ left: 0, width: 400 }),
  };
  revealCurrentChip(chips);
  assert.equal(chips.scrollLeft, 0);
});

test("markScrollableTable adds keyboard access only when a table overflows", () => {
  const attributes = new Map();
  const wrap = { scrollWidth: 900, clientWidth: 400, tabIndex: -1, ...classList(attributes) };
  const remove = wrap.removeAttribute.bind(wrap);
  wrap.removeAttribute = (key) => {
    remove(key);
    if (key === "tabindex") wrap.tabIndex = -1;
  };
  markScrollableTable(wrap);
  assert.equal(wrap.tabIndex, 0);
  assert.equal(attributes.get("role"), "region");
  assert.equal(attributes.get("aria-label"), "Scrollable table");

  wrap.scrollWidth = 380;
  markScrollableTable(wrap);
  assert.equal(wrap.tabIndex, -1);
  assert.equal(attributes.has("role"), false);
  assert.equal(attributes.has("aria-label"), false);
});

test("markScrollableTable keeps a label the table already had", () => {
  const attributes = new Map([["aria-label", "Orders"]]);
  const wrap = { scrollWidth: 900, clientWidth: 400, tabIndex: -1, ...classList(attributes) };
  markScrollableTable(wrap);
  assert.equal(attributes.get("aria-label"), "Orders");
  assert.equal(wrap.tabIndex, 0);

  wrap.scrollWidth = 380;
  markScrollableTable(wrap);
  assert.equal(attributes.get("aria-label"), "Orders");
});

test("compactActionSelects keeps the courier username but preserves the full label", () => {
  const attributes = new Map();
  const empty = {
    value: "",
    textContent: "Choose courier",
    dataset: {},
    setAttribute(key, value) { attributes.set("empty-" + key, value); },
  };
  const option = {
    value: "3",
    textContent: "demo-courier · 2 active · 0 failed",
    dataset: {},
    setAttribute(key, value) { attributes.set(key, value); },
  };
  const root = { querySelectorAll: () => [{ options: [empty, option] }] };
  compactActionSelects(root);
  assert.equal(empty.textContent, "Courier");
  assert.equal(empty.title, "Choose courier");
  assert.equal(attributes.get("empty-aria-label"), "Choose courier");
  assert.equal(option.textContent, "demo-courier");
  assert.equal(option.title, "demo-courier · 2 active · 0 failed");
  assert.equal(attributes.get("aria-label"), "demo-courier · 2 active · 0 failed");

  compactActionSelects(root);
  assert.equal(empty.textContent, "Courier");
  assert.equal(attributes.get("empty-aria-label"), "Choose courier");
});

test("enhanceLayout updates chips and tables under its root", () => {
  const selected = { getBoundingClientRect: () => ({ left: 320, width: 80 }) };
  const chips = {
    clientWidth: 240,
    scrollWidth: 720,
    scrollLeft: 0,
    querySelector: () => selected,
    getBoundingClientRect: () => ({ left: 0, width: 240 }),
    ...scrollState(),
  };
  const attributes = new Map();
  const wrap = {
    scrollWidth: 700,
    clientWidth: 240,
    scrollLeft: 0,
    tabIndex: -1,
    ...classList(attributes),
    ...scrollState(),
  };
  const seen = [];
  enhanceLayout({
    querySelectorAll(selector) {
      seen.push(selector);
      if (selector === ".chips") return [chips];
      if (selector === ".table-wrap") return [wrap];
      return [];
    },
  });
  assert.deepEqual(seen, [".chips", ".table-wrap", ".table .actions select"]);
  assert.equal(chips.scrollLeft, 240);
  assert.equal(chips.classList.contains("is-scrollable"), true);
  assert.equal(chips.classList.contains("can-scroll-start"), true);
  assert.equal(chips.classList.contains("can-scroll-end"), true);
  assert.equal(wrap.tabIndex, 0);
  assert.equal(attributes.get("role"), "region");
  assert.equal(wrap.classList.contains("can-scroll-end"), true);
});
