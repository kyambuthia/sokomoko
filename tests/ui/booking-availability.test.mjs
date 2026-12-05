import assert from "node:assert/strict";
import test from "node:test";
import { setImmediate } from "node:timers/promises";

class Element {
  constructor() {
    this.value = "";
    this.hidden = false;
    this.disabled = false;
    this.textContent = "";
    this.children = [];
    this.listeners = new Map();
  }
  addEventListener(type, listener) { this.listeners.set(type, listener); }
  append(child) { this.children.push(child); }
  replaceChildren(...children) { this.children = children; }
  querySelectorAll() { return []; }
}

globalThis.HTMLElement = Element;
const { UIBookingAvailability } = await import("../../internal/ui/static/scripts/ui/booking-availability.js");

function setup(t, { resourceID = "42", date = "2026-12-06" } = {}) {
  const previousDocument = globalThis.document;
  globalThis.document = { createElement: () => new Element() };
  t.after(() => { globalThis.document = previousDocument; });

  const requests = [];
  t.mock.method(globalThis, "fetch", (url) => {
    requests.push(url);
    return Promise.resolve({
      ok: true,
      json: async () => ({ slots: [{ local_start: "2026-12-06T09:00" }] }),
    });
  });

  const widget = new UIBookingAvailability();
  widget.dataset = { serviceSlug: "haircut" };
  const dateInput = new Element();
  dateInput.value = date;
  const slotSelect = new Element();
  const slotLabel = new Element();
  const manualInput = new Element();
  const status = new Element();
  const resourceInput = new Element();
  resourceInput.value = resourceID;
  const controls = new Map([
    ["[data-availability-date]", dateInput],
    ["[data-availability-slots]", slotSelect],
    ["[data-availability-label]", slotLabel],
    ["[data-manual-start]", manualInput],
    ["[data-availability-status]", status],
    ["[data-availability-chips]", null],
    ['[name="resource_id"]', resourceID === null ? null : resourceInput],
  ]);
  widget.querySelector = (selector) => controls.get(selector) ?? null;
  return { widget, requests, resourceInput, slotSelect, status };
}

test("availability requests include the selected resource", async (t) => {
  const { widget, requests, slotSelect } = setup(t);
  widget.connectedCallback();
  await setImmediate();
  await setImmediate();

  assert.deepEqual(requests, ["/services/haircut/availability?date=2026-12-06&resource_id=42"]);
  assert.deepEqual(slotSelect.children.map((option) => option.value), ["", "2026-12-06T09:00"]);
});

test("changing the resource reloads availability for that resource", async (t) => {
  const { widget, requests, resourceInput } = setup(t);
  widget.connectedCallback();
  await setImmediate();
  await setImmediate();

  resourceInput.value = "43";
  resourceInput.listeners.get("change")();
  await setImmediate();
  await setImmediate();

  assert.equal(requests.length, 2);
  assert.equal(requests[1], "/services/haircut/availability?date=2026-12-06&resource_id=43");
});

test("availability requests omit resource_id when there is no picker", async (t) => {
  const { widget, requests } = setup(t, { resourceID: null });
  widget.connectedCallback();
  await setImmediate();
  await setImmediate();

  assert.deepEqual(requests, ["/services/haircut/availability?date=2026-12-06"]);
});
