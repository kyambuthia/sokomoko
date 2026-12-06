import assert from "node:assert/strict";
import test from "node:test";

class FakeElement {
  constructor(tag = "div") {
    this.tagName = tag;
    this.className = "";
    this.attributes = new Map();
    this.children = [];
    this.textContent = "";
    this.listeners = new Map();
  }
  setAttribute(key, value) {
    this.attributes.set(key, String(value));
  }
  getAttribute(key) {
    return this.attributes.get(key) ?? null;
  }
  append(...nodes) {
    this.children.push(...nodes);
  }
  replaceChildren(...nodes) {
    this.children = nodes;
  }
  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }
  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }
  emit(type) {
    for (const handler of this.listeners.get(type) || []) handler({ type });
  }
}

class FakeMeta extends FakeElement {
  constructor(media, content) {
    super("meta");
    if (media !== undefined) this.setAttribute("media", media);
    this.setAttribute("content", content);
  }
}

class FakeDocument {
  constructor({ metas = [], toggles = [] } = {}) {
    this.documentElement = { dataset: {} };
    this.metas = metas;
    this.toggles = toggles;
    this.body = new FakeElement("body");
  }
  querySelector(selector) {
    if (selector === 'meta[name="icon-sprite"]') return null;
    return null;
  }
  querySelectorAll(selector) {
    if (selector === 'meta[name="theme-color"]') return this.metas;
    if (selector === "ui-theme-toggle") return this.toggles;
    return [];
  }
  createElement(tag) {
    return new FakeElement(tag);
  }
  createElementNS(_namespace, tag) {
    return new FakeElement(tag);
  }
}

function mediaQuery(matches) {
  const listeners = new Set();
  return {
    matches,
    addEventListener(type, handler) {
      if (type === "change") listeners.add(handler);
    },
    removeEventListener(type, handler) {
      if (type === "change") listeners.delete(handler);
    },
    emit(next) {
      this.matches = next;
      for (const handler of [...listeners]) handler({ matches: next });
    },
    get listenerCount() {
      return listeners.size;
    },
  };
}

function setup(t, { systemDark = false, metas = [], extraMetas = [] } = {}) {
  const media = mediaQuery(systemDark);
  const document = new FakeDocument({ metas: [...metas, ...extraMetas] });
  const storage = {
    value: null,
    setItem(key, value) {
      this.value = [key, value];
    },
  };
  const previous = {
    document: globalThis.document,
    window: globalThis.window,
    localStorage: globalThis.localStorage,
  };
  globalThis.document = document;
  globalThis.window = { matchMedia: () => media };
  globalThis.localStorage = storage;
  t.after(() => {
    if (previous.document === undefined) delete globalThis.document;
    else globalThis.document = previous.document;
    if (previous.window === undefined) delete globalThis.window;
    else globalThis.window = previous.window;
    if (previous.localStorage === undefined) delete globalThis.localStorage;
    else globalThis.localStorage = previous.localStorage;
  });
  return { document, media, storage };
}

function connect(document) {
  const button = new FakeElement("button");
  const toggle = new UIThemeToggle();
  toggle.querySelector = (selector) => selector === "button" ? button : null;
  document.toggles.push(toggle);
  toggle.connectedCallback();
  return { toggle, button };
}

globalThis.HTMLElement = class {};
const { syncThemeColor, UIThemeToggle } = await import("../../internal/ui/static/scripts/ui/theme-toggle.js");

test("theme toggle switches the explicit theme and theme-color metas", (t) => {
  const light = new FakeMeta("(prefers-color-scheme: light)", "#ffffff");
  const dark = new FakeMeta("(prefers-color-scheme: dark)", "#000000");
  const { document, storage } = setup(t, { metas: [light, dark] });
  const { toggle, button } = connect(document);

  assert.equal(button.getAttribute("aria-label"), "Use dark appearance");
  assert.equal(light.getAttribute("content"), "#ffffff");
  assert.equal(dark.getAttribute("content"), "#000000");

  button.emit("click");
  assert.equal(document.documentElement.dataset.theme, "dark");
  assert.deepEqual(storage.value, ["sokomoko-theme", "dark"]);
  assert.equal(light.getAttribute("content"), "#000000");
  assert.equal(dark.getAttribute("content"), "#000000");
  assert.equal(button.getAttribute("aria-label"), "Use light appearance");

  button.emit("click");
  assert.equal(document.documentElement.dataset.theme, "light");
  assert.deepEqual(storage.value, ["sokomoko-theme", "light"]);
  assert.equal(light.getAttribute("content"), "#ffffff");
  assert.equal(dark.getAttribute("content"), "#ffffff");
  assert.equal(button.getAttribute("aria-label"), "Use dark appearance");
});

test("syncThemeColor follows an explicit theme for every theme-color meta", (t) => {
  const light = new FakeMeta("(prefers-color-scheme: light)", "#000000");
  const dark = new FakeMeta("(prefers-color-scheme: dark)", "#ffffff");
  const plain = new FakeMeta(undefined, "#000000");
  const { document } = setup(t, { metas: [light, dark, plain] });

  document.documentElement.dataset.theme = "light";
  syncThemeColor();
  assert.deepEqual([light, dark, plain].map((meta) => meta.getAttribute("content")), ["#ffffff", "#ffffff", "#ffffff"]);

  document.documentElement.dataset.theme = "dark";
  syncThemeColor();
  assert.deepEqual([light, dark, plain].map((meta) => meta.getAttribute("content")), ["#000000", "#000000", "#000000"]);
});

test("theme toggle follows OS changes until disconnected", (t) => {
  const light = new FakeMeta("(prefers-color-scheme: light)", "#ffffff");
  const dark = new FakeMeta("(prefers-color-scheme: dark)", "#000000");
  const plain = new FakeMeta(undefined, "#ffffff");
  const { document, media } = setup(t, { systemDark: true, metas: [light, dark, plain] });
  const { toggle, button } = connect(document);

  assert.equal(media.listenerCount, 1);
  assert.equal(plain.getAttribute("content"), "#000000");
  assert.equal(button.getAttribute("aria-label"), "Use light appearance");

  media.emit(false);
  assert.equal(plain.getAttribute("content"), "#ffffff");
  assert.equal(light.getAttribute("content"), "#ffffff");
  assert.equal(dark.getAttribute("content"), "#000000");
  assert.equal(button.getAttribute("aria-label"), "Use dark appearance");

  toggle.disconnectedCallback();
  assert.equal(media.listenerCount, 0);
  media.emit(true);
  assert.equal(plain.getAttribute("content"), "#ffffff");
  assert.equal(button.getAttribute("aria-label"), "Use dark appearance");
});
