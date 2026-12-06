import assert from "node:assert/strict";
import test from "node:test";

class FakeHTMLElement {
  constructor() {
    this.attributes = new Map();
    this.style = {};
    this.hidden = false;
  }
  setAttribute(key, value) {
    this.attributes.set(key, String(value));
  }
  removeAttribute(key) {
    this.attributes.delete(key);
  }
  hasAttribute(key) {
    return this.attributes.has(key) || (key === "hidden" && this.hidden);
  }
}
globalThis.HTMLElement = FakeHTMLElement;

const { bindOsmPicker, formatLocationPin, parseLocationPin, UIOsmPickerElement, UIOsmMap } =
  await import("../../internal/ui/static/scripts/ui/osm-map.js");

class FakeInput {
  constructor(type = "text") {
    this.value = "";
    this.type = type;
    this.name = "";
    this.hidden = false;
    this.attributes = new Map();
    this.listeners = new Map();
  }
  setAttribute(key, value) {
    this.attributes.set(key, String(value));
    if (key === "name") this.name = String(value);
    if (key === "hidden") this.hidden = true;
  }
  removeAttribute(key) {
    this.attributes.delete(key);
    if (key === "name") this.name = "";
    if (key === "hidden") this.hidden = false;
  }
  hasAttribute(key) {
    return (key === "hidden" && this.hidden) || this.attributes.has(key);
  }
  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }
  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }
  dispatch(type) {
    for (const handler of this.listeners.get(type) || []) {
      handler({ type, target: this, preventDefault() {} });
    }
  }
}

class FakeButton extends FakeInput {
  constructor(attributes = {}) {
    super("button");
    for (const [key, value] of Object.entries(attributes)) this.setAttribute(key, value);
  }
  dispatch(type) {
    let prevented = false;
    const event = { type, target: this, preventDefault() { prevented = true; } };
    for (const handler of this.listeners.get(type) || []) handler(event);
    return prevented;
  }
}

class FakeMap {
  constructor(lat = -1.286389, lng = 36.817223) {
    this._lat = lat;
    this._lng = lng;
    this.listeners = new Map();
    this.pinCalls = [];
  }
  get lat() { return this._lat; }
  get lng() { return this._lng; }
  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }
  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }
  setPin(lat, lng, recenter) {
    this.pinCalls.push({ lat, lng, recenter });
    this._lat = lat;
    this._lng = lng;
    this.emitChange({ lat, lng });
  }
  clearPin() {
    this.clearCalls = (this.clearCalls || 0) + 1;
  }
  emitChange(detail = { lat: this._lat, lng: this._lng }) {
    for (const handler of this.listeners.get("change") || []) {
      handler({ type: "change", detail, target: this });
    }
  }
}

class FakeRoot {
  constructor({ map = null, latInput = null, lngInput = null, clearButtons = [], status = null } = {}) {
    this.map = map;
    this.latInput = latInput;
    this.lngInput = lngInput;
    this.clearButtons = clearButtons;
    this.status = status;
  }
  querySelector(selector) {
    if (selector === "ui-osm-map") return this.map;
    if (selector.includes("[data-osm-lat]")) return this.latInput;
    if (selector.includes("[data-osm-lng]")) return this.lngInput;
    if (selector === "[data-map-status]") return this.status;
    return null;
  }
  querySelectorAll(selector) {
    return selector === "[data-osm-clear]" ? this.clearButtons : [];
  }
}

function pickerSetup({ hidden = true, clearButtons = [], status = null } = {}) {
  const map = new FakeMap();
  const latInput = new FakeInput(hidden ? "hidden" : "text");
  const lngInput = new FakeInput(hidden ? "hidden" : "text");
  const root = new FakeRoot({ map, latInput, lngInput, clearButtons, status });
  const picker = bindOsmPicker(root);
  return { map, latInput, lngInput, root, picker };
}

test("formatLocationPin and parseLocationPin round-trip coordinates and note", () => {
  const text = formatLocationPin(-1.286389, 36.817223, "Gate B, call on arrival");
  const parsed = parseLocationPin(text);
  assert.ok(parsed);
  assert.equal(parsed.lat, -1.286389);
  assert.equal(parsed.lng, 36.817223);
  assert.equal(parsed.note, "Gate B, call on arrival");
  assert.equal(parsed.url, "https://www.openstreetmap.org/?mlat=-1.286389&mlon=36.817223#map=16/-1.286389/36.817223");
});

test("parseLocationPin ignores regular chat text and out-of-range coordinates", () => {
  assert.equal(parseLocationPin("Hello, when will my order arrive?"), null);
  assert.equal(parseLocationPin("https://www.openstreetmap.org/?mlat=95.0&mlon=36.8"), null);
  assert.equal(parseLocationPin("https://www.openstreetmap.org/?mlat=-1.2&mlon=200.0"), null);
});

test("map changes write six-decimal coordinates and name hidden search inputs", () => {
  const status = new FakeInput("span");
  const { map, latInput, lngInput, picker } = pickerSetup({ status });
  assert.ok(picker);

  map.emitChange({ lat: -1.23456789, lng: 36.9 });

  assert.equal(latInput.value, "-1.234568");
  assert.equal(lngInput.value, "36.900000");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");
  assert.equal(latInput.attributes.get("name"), "lat");
  assert.equal(lngInput.attributes.get("name"), "lng");
  assert.equal(status.textContent, "Map pin set.");
});

test("coordinates typed into ordinary inputs recenter and pin the map", () => {
  const { map, latInput, lngInput } = pickerSetup({ hidden: false });

  latInput.value = "1.23456789";
  lngInput.value = "-2.5";
  latInput.dispatch("input");

  assert.deepEqual(map.pinCalls, [{ lat: 1.23456789, lng: -2.5, recenter: true }]);
  assert.equal(latInput.name, "");
  assert.equal(lngInput.name, "");

  lngInput.value = "3.25";
  lngInput.dispatch("change");
  assert.deepEqual(map.pinCalls.at(-1), { lat: 1.234568, lng: 3.25, recenter: true });
});

test("blank or non-finite input values do not move the map", () => {
  const { map, latInput, lngInput } = pickerSetup({ hidden: false });

  latInput.value = "";
  lngInput.value = "36.8";
  latInput.dispatch("input");
  latInput.value = "not-a-coordinate";
  latInput.dispatch("change");

  assert.deepEqual(map.pinCalls, []);
});

test("the clear button empties coordinates and removes hidden search names when requested", () => {
  const clear = new FakeButton({ "data-osm-clear": "", "data-clear-name": "" });
  const { latInput, lngInput } = pickerSetup({ clearButtons: [clear] });
  latInput.setAttribute("name", "lat");
  lngInput.setAttribute("name", "lng");
  latInput.value = "-1.286389";
  lngInput.value = "36.817223";

  assert.equal(clear.dispatch("click"), true);
  assert.equal(latInput.value, "");
  assert.equal(lngInput.value, "");
  assert.equal(latInput.name, "");
  assert.equal(lngInput.name, "");
  assert.equal(latInput.hasAttribute("name"), false);
  assert.equal(lngInput.hasAttribute("name"), false);
});

test("the clear button also clears the map pin and updates the status text", () => {
  const clear = new FakeButton({ "data-osm-clear": "" });
  const status = new FakeInput("span");
  const { map, latInput, lngInput } = pickerSetup({ clearButtons: [clear], status });
  latInput.value = "-1.286389";
  lngInput.value = "36.817223";

  clear.dispatch("click");

  assert.equal(map.clearCalls, 1);
  assert.equal(status.textContent, "Map pin cleared.");
});

test("typing leaves coordinate text alone until change normalizes it", (t) => {
  const previousDocument = globalThis.document;
  globalThis.document = { activeElement: null };
  t.after(() => {
    if (previousDocument === undefined) delete globalThis.document;
    else globalThis.document = previousDocument;
  });

  const { map, latInput, lngInput } = pickerSetup({ hidden: false });
  globalThis.document.activeElement = latInput;
  latInput.value = "1.23456789";
  lngInput.value = "-2.5";
  latInput.dispatch("input");

  assert.deepEqual(map.pinCalls, [{ lat: 1.23456789, lng: -2.5, recenter: true }]);
  assert.equal(latInput.value, "1.23456789");
  assert.equal(lngInput.value, "-2.5");

  latInput.dispatch("change");
  assert.equal(latInput.value, "1.234568");
  assert.equal(lngInput.value, "-2.500000");
});

test("the clear button keeps hidden input names unless data-clear-name is set", () => {
  const clear = new FakeButton({ "data-osm-clear": "" });
  const { latInput, lngInput } = pickerSetup({ clearButtons: [clear] });
  latInput.setAttribute("name", "lat");
  lngInput.setAttribute("name", "lng");
  latInput.value = "-1.286389";
  lngInput.value = "36.817223";

  clear.dispatch("click");
  assert.equal(latInput.value, "");
  assert.equal(lngInput.value, "");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");
});

test("a picker needs both a map and coordinate inputs", () => {
  const root = new FakeRoot({ latInput: new FakeInput(), lngInput: new FakeInput() });
  assert.equal(bindOsmPicker(root), null);
});

test("UIOsmPickerElement is a custom element that binds on connect and unbinds on disconnect", () => {
  assert.ok(UIOsmPickerElement.prototype instanceof FakeHTMLElement);

  const map = new FakeMap();
  const latInput = new FakeInput("hidden");
  const lngInput = new FakeInput("hidden");
  const root = new FakeRoot({ map, latInput, lngInput });
  const element = new UIOsmPickerElement();
  element.querySelector = (selector) => root.querySelector(selector);
  element.querySelectorAll = (selector) => root.querySelectorAll(selector);

  element.connectedCallback();
  assert.ok(element._picker);

  map.emitChange({ lat: -1.25, lng: 36.75 });
  assert.equal(latInput.value, "-1.250000");
  assert.equal(lngInput.value, "36.750000");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");

  latInput.value = "-1.5";
  lngInput.value = "36.25";
  latInput.dispatch("change");
  assert.deepEqual(map.pinCalls, [{ lat: -1.5, lng: 36.25, recenter: true }]);

  element.disconnectedCallback();
  assert.equal(element._picker, null);

  map.emitChange({ lat: 0, lng: 0 });
  assert.equal(latInput.value, "-1.500000");
  assert.equal(lngInput.value, "36.250000");

  lngInput.value = "35";
  lngInput.dispatch("input");
  assert.deepEqual(map.pinCalls, [{ lat: -1.5, lng: 36.25, recenter: true }]);
});

test("UIOsmMap.clearPin hides the marker and clears the pinned coordinates", () => {
  const map = new UIOsmMap();
  map.pin = new FakeHTMLElement();
  map._pinned = true;
  map.setAttribute("lat", "-1.286389");
  map.setAttribute("lng", "36.817223");
  map.render = () => {};

  map.clearPin();

  assert.equal(map._pinned, false);
  assert.equal(map.pin.hidden, true);
  assert.equal(map.pin.hasAttribute("hidden"), true);
  assert.equal(map.hasAttribute("lat"), false);
  assert.equal(map.hasAttribute("lng"), false);
});
