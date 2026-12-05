import assert from "node:assert/strict";
import test from "node:test";

class Element {
  constructor() {
    this.attributes = new Map();
    this.listeners = new Map();
    this.innerHTML = "";
    this.textContent = "";
    this.dataset = {};
    this.tagName = "DIV";
  }
  getAttribute(key) { return this.attributes.get(key) ?? null; }
  setAttribute(key, value) { this.attributes.set(key, String(value)); }
  addEventListener(type, listener) { this.listeners.set(type, listener); }
  removeEventListener(type) { this.listeners.delete(type); }
  contains() { return false; }
  querySelector() { return null; }
  querySelectorAll() { return []; }
}

globalThis.HTMLElement = Element;
const { UILiveRegion, stableLiveHTML } = await import("../../internal/ui/static/scripts/ui/live.js");

function setup(t) {
  t.mock.method(globalThis, "setInterval", () => 1);
  t.mock.method(globalThis, "clearInterval", () => {});
  const previousDocument = globalThis.document;
  const previousLocation = globalThis.location;
  globalThis.document = {
    hidden: false,
    activeElement: null,
    addEventListener() {},
    removeEventListener() {},
  };
  globalThis.location = { href: "http://admin.test/orders?status=pending" };
  t.after(() => {
    globalThis.document = previousDocument;
    globalThis.location = previousLocation;
  });
  const target = new Element();
  target.attributes.set("data-live", "orders");
  target.innerHTML = "<p>old</p>";
  const status = new Element();
  status.tagName = "A";
  const region = new UILiveRegion();
  region.targets = [target];
  region.status = status;
  region.connected = true;
  region.pending = false;
  region.failed = false;
  region.touchedAt = 0;
  region.lastUpdated = Date.now();
  region.generation = 1;
  return { region, target, status };
}

test("stableLiveHTML ignores client-upgraded relative time", () => {
  const server = '<p><ui-relative-time datetime="2026-12-05T12:00:00Z">2026-12-05 12:00</ui-relative-time></p>';
  const client = '<p><ui-relative-time datetime="2026-12-05T12:00:00Z">2 hours ago</ui-relative-time></p>';
  assert.equal(stableLiveHTML(server), stableLiveHTML(client));
});

test("live region swaps only matching server-rendered regions", async (t) => {
  const { region, target, status } = setup(t);
  region.announcer = new Element();
  let fetches = 0;
  t.mock.method(globalThis, "fetch", async () => {
    fetches++;
    return { ok: true, text: async () => "<p>new</p>" };
  });
  globalThis.DOMParser = class {
    parseFromString() {
      return { querySelector: (selector) => selector === '[data-live="orders"]' ? { innerHTML: "<p>new</p>" } : null };
    }
  };
  await region.refresh();
  assert.equal(fetches, 1);
  assert.equal(target.innerHTML, "<p>new</p>");
  assert.match(status.textContent, /updated just now/);
  assert.equal(status.dataset.state, "current");
  assert.equal(region.announcer.textContent, "Page updated");
});

test("live region does not replace a region while a field or disclosure is active", async (t) => {
  const { region, target } = setup(t);
  const active = {};
  globalThis.document.activeElement = active;
  target.contains = (node) => node === active;
  let fetches = 0;
  t.mock.method(globalThis, "fetch", async () => {
    fetches++;
    return { ok: true, text: async () => "<p>new</p>" };
  });
  await region.refresh();
  assert.equal(fetches, 0);
  assert.equal(target.innerHTML, "<p>old</p>");
});

test("live region pauses after typing and reports failures", async (t) => {
  const { region, status } = setup(t);
  region.touchedAt = Date.now();
  let fetches = 0;
  t.mock.method(globalThis, "fetch", async () => {
    fetches++;
    return { ok: false, status: 500 };
  });
  await region.refresh();
  assert.equal(fetches, 0);
  assert.equal(status.dataset.state, "paused");

  region.touchedAt = 0;
  await region.refresh();
  assert.equal(fetches, 1);
  assert.equal(status.dataset.state, "stale");
  assert.match(status.textContent, /reconnecting/);
});
