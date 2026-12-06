import assert from "node:assert/strict";
import test from "node:test";

class FakeElement {
  constructor(tag = "div") {
    this.tagName = tag;
    this.className = "";
    this.attributes = new Map();
    this.children = [];
    this.textContent = "";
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
  remove() {
    this.removed = true;
  }
}

globalThis.document = {
  body: new FakeElement("body"),
  createElement: (tag) => new FakeElement(tag),
  createElementNS: (_namespace, tag) => new FakeElement(tag),
  querySelector: () => null,
};

const { toast } = await import("../../internal/ui/static/scripts/ui/core.js");

test("error toasts are assertive alerts while other toasts stay polite", (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });

  toast("Saved", "success");
  const region = document.body.children[0];
  const polite = region.children.at(-1);
  assert.equal(polite.getAttribute("role"), "status");
  assert.equal(polite.getAttribute("aria-live"), "polite");

  toast("Could not save", "error");
  const alert = region.children.at(-1);
  assert.equal(region.getAttribute("role"), "alert");
  assert.equal(region.getAttribute("aria-live"), "assertive");
  assert.equal(alert.getAttribute("role"), "alert");
  assert.equal(alert.getAttribute("aria-live"), "assertive");
});
