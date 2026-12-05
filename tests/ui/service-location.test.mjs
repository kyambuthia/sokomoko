import assert from "node:assert/strict";
import test from "node:test";

class FakeElement {
  constructor() {
    this.hidden = false;
    this.disabled = false;
    this.textContent = "";
    this.value = "";
    this.name = "";
    this.type = "";
    this.attributes = new Map();
    this.listeners = new Map();
  }
  setAttribute(key, value) {
    this.attributes.set(key, String(value));
    if (key === "name") this.name = String(value);
  }
  removeAttribute(key) {
    this.attributes.delete(key);
    if (key === "name") this.name = "";
  }
  hasAttribute(key) {
    return this.attributes.has(key);
  }
  addEventListener(type, handler) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(handler);
  }
  removeEventListener(type, handler) {
    this.listeners.set(type, (this.listeners.get(type) || []).filter((entry) => entry !== handler));
  }
  dispatch(type) {
    let prevented = false;
    const event = { type, target: this, preventDefault() { prevented = true; } };
    for (const handler of this.listeners.get(type) || []) handler(event);
    return prevented;
  }
}

class FakeMap extends FakeElement {
  constructor(lat = -1.286389, lng = 36.817223) {
    super();
    this._lat = lat;
    this._lng = lng;
    this.pinCalls = [];
  }
  get lat() { return this._lat; }
  get lng() { return this._lng; }
  setPin(lat, lng, recenter) {
    this.pinCalls.push({ lat, lng, recenter });
    this._lat = lat;
    this._lng = lng;
    this.emitChange({ lat, lng });
  }
  emitChange(detail = { lat: this._lat, lng: this._lng }) {
    for (const handler of this.listeners.get("change") || []) {
      handler({ type: "change", detail, target: this });
    }
  }
}

class FakeForm extends FakeElement {
  constructor(areaInput, radiusSelect) {
    super();
    this.areaInput = areaInput;
    this.radiusSelect = radiusSelect;
    this.submits = 0;
  }
  querySelector(selector) {
    if (selector === 'input[name="area"]') return this.areaInput;
    if (selector === 'select[name="radius_km"]') return this.radiusSelect;
    return null;
  }
  requestSubmit() {
    this.submits++;
  }
}

globalThis.HTMLElement = FakeElement;
const { UIServiceLocation } = await import("../../internal/ui/static/scripts/ui/service-location.js");

function setup(t, { withGeolocation = true, withMap = true } = {}) {
  const previousNavigator = Object.getOwnPropertyDescriptor(globalThis, "navigator");
  const positions = [];
  const geolocation = {
    getCurrentPosition(success, error, options) {
      positions.push({ success, error, options });
    },
  };
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: withGeolocation ? { geolocation } : {},
  });
  t.after(() => {
    if (previousNavigator) Object.defineProperty(globalThis, "navigator", previousNavigator);
    else delete globalThis.navigator;
  });

  const latInput = new FakeElement();
  latInput.type = "hidden";
  const lngInput = new FakeElement();
  lngInput.type = "hidden";
  const button = new FakeElement();
  button.type = "button";
  button.hidden = true;
  const status = new FakeElement();
  const areaInput = new FakeElement();
  const radiusSelect = new FakeElement();
  const form = new FakeForm(areaInput, radiusSelect);
  const map = withMap ? new FakeMap() : null;

  const widget = new UIServiceLocation();
  const controls = new Map([
    ["form", form],
    ["ui-osm-map", map],
    ["[data-use-location]", button],
    ["[data-service-lat]", latInput],
    ["[data-service-lng]", lngInput],
    ["[data-location-status]", status],
  ]);
  widget.querySelector = (selector) => controls.get(selector) ?? null;
  widget.querySelectorAll = (selector) => selector === "[data-osm-clear]" ? [] : [];
  widget.connectedCallback();

  return { widget, latInput, lngInput, button, status, areaInput, radiusSelect, form, map, positions };
}

test("search-location map selection fills the hidden service fields", (t) => {
  const { map, latInput, lngInput } = setup(t);

  map.emitChange({ lat: -1.987654321, lng: 36.123456789 });

  assert.equal(latInput.value, "-1.987654");
  assert.equal(lngInput.value, "36.123457");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");
});

test("service coordinate input changes move the map", (t) => {
  const { map, latInput, lngInput } = setup(t);

  latInput.value = "-1.5";
  lngInput.value = "36.25";
  latInput.dispatch("input");

  assert.deepEqual(map.pinCalls, [{ lat: -1.5, lng: 36.25, recenter: true }]);
});

test("browser geolocation still works when an OpenStreetMap is present", (t) => {
  const { map, latInput, lngInput, button, radiusSelect, form, positions } = setup(t);
  assert.equal(button.hidden, false);

  button.dispatch("click");
  assert.equal(positions.length, 1);
  assert.equal(button.disabled, true);
  assert.equal(button.attributes.get("aria-busy"), "true");

  positions[0].success({ coords: { latitude: -1.23456789, longitude: 36.9 } });

  assert.equal(latInput.value, "-1.234568");
  assert.equal(lngInput.value, "36.900000");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");
  assert.equal(radiusSelect.value, "10");
  assert.equal(form.submits, 1);
  assert.deepEqual(map.pinCalls, [{ lat: -1.234568, lng: 36.9, recenter: true }]);
});

test("without navigator.geolocation the map picker is still wired up", (t) => {
  const { map, latInput, lngInput, button, positions } = setup(t, { withGeolocation: false });
  assert.equal(button.hidden, true);

  map.emitChange({ lat: -1.25, lng: 36.75 });
  assert.equal(latInput.value, "-1.250000");
  assert.equal(lngInput.value, "36.750000");
  assert.equal(latInput.name, "lat");
  assert.equal(lngInput.name, "lng");

  latInput.value = "-1.4";
  lngInput.value = "36.6";
  latInput.dispatch("change");
  assert.deepEqual(map.pinCalls, [{ lat: -1.4, lng: 36.6, recenter: true }]);
  assert.equal(positions.length, 0);
});

test("typing an area clears picked coordinates and their search names", (t) => {
  const { areaInput, latInput, lngInput } = setup(t);
  latInput.setAttribute("name", "lat");
  lngInput.setAttribute("name", "lng");
  latInput.value = "-1.286389";
  lngInput.value = "36.817223";

  areaInput.dispatch("input");

  assert.equal(latInput.value, "");
  assert.equal(lngInput.value, "");
  assert.equal(latInput.name, "");
  assert.equal(lngInput.name, "");
  assert.equal(latInput.hasAttribute("name"), false);
  assert.equal(lngInput.hasAttribute("name"), false);
});
