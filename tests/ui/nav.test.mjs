import assert from "node:assert/strict";
import test from "node:test";

class Element {
  constructor() {
    this.attributes = new Map();
    this.listeners = new Map();
    this.hidden = false;
    this.textContent = "";
  }
  setAttribute(key, value) { this.attributes.set(key, String(value)); }
  addEventListener(type, listener) { this.listeners.set(type, listener); }
  querySelector() { return null; }
}

globalThis.HTMLElement = Element;

function setup(t) {
  const previousDocument = globalThis.document;
  const previousStorage = globalThis.localStorage;
  const classes = new Set();
  globalThis.document = {
    documentElement: {
      classList: {
        contains: (name) => classes.has(name),
        toggle(name, open) {
          if (open) classes.add(name); else classes.delete(name);
        },
        add: (name) => classes.add(name),
      },
    },
  };
  const stored = new Map();
  globalThis.localStorage = {
    getItem: (key) => stored.get(key) ?? null,
    setItem: (key, value) => stored.set(key, value),
    removeItem: (key) => stored.delete(key),
  };
  t.after(() => {
    globalThis.document = previousDocument;
    globalThis.localStorage = previousStorage;
  });

  const flyout = new Element();
  const button = new Element();
  button.hidden = true;
  button.querySelector = () => flyout;
  const { UIRailToggle, revealCurrentNav } = globalThis.__navModule;
  const toggle = new UIRailToggle();
  toggle.querySelector = () => button;
  toggle.connectedCallback();
  return { toggle, button, flyout, classes, stored, revealCurrentNav };
}

test("rail toggle reveals labels, persists the choice, and updates aria", async (t) => {
  globalThis.__navModule = await import("../../internal/ui/static/scripts/ui/nav.js");
  const { toggle, button, flyout, classes, stored } = setup(t);
  assert.equal(button.hidden, false);
  assert.equal(button.attributes.get("aria-pressed"), "false");
  assert.equal(flyout.textContent, "Show labels");

  button.listeners.get("click")();
  assert.equal(classes.has("ws-rail-open"), true);
  assert.equal(stored.get("sokomoko-ws-rail"), "open");
  assert.equal(button.attributes.get("aria-pressed"), "true");
  assert.equal(flyout.textContent, "Hide labels");

  button.listeners.get("click")();
  assert.equal(classes.has("ws-rail-open"), false);
  assert.equal(stored.has("sokomoko-ws-rail"), false);
  assert.equal(flyout.textContent, "Show labels");
});

test("revealCurrentNav centres the active item in a scrolling strip", async (t) => {
  globalThis.__navModule = globalThis.__navModule || await import("../../internal/ui/static/scripts/ui/nav.js");
  const { revealCurrentNav } = setup(t);
  const current = { offsetLeft: 400, offsetWidth: 80 };
  const list = {
    scrollWidth: 900,
    clientWidth: 300,
    scrollLeft: 0,
    querySelector: (selector) => selector === '[aria-current="page"]' ? current : null,
  };
  const nav = { querySelector: (selector) => selector === ".ws-nav__list" ? list : null };
  revealCurrentNav(nav);
  assert.equal(list.scrollLeft, 290);
});

test("revealCurrentChip centres the selected filter chip", async (t) => {
  globalThis.__navModule = globalThis.__navModule || await import("../../internal/ui/static/scripts/ui/nav.js");
  const { revealCurrentChip } = globalThis.__navModule;
  const current = { offsetLeft: 490, offsetWidth: 96 };
  const chips = {
    scrollWidth: 700,
    clientWidth: 390,
    scrollLeft: 0,
    querySelector: (selector) => selector === '[aria-current="page"]' ? current : null,
  };
  revealCurrentChip(chips);
  assert.equal(chips.scrollLeft, 343);
});
