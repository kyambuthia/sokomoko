const TILE_SIZE = 256;
const MIN_ZOOM = 3;
const MAX_ZOOM = 18;
const DEFAULT_LAT = -1.286389;
const DEFAULT_LNG = 36.817223;
const DEFAULT_ZOOM = 15;

export function clampLat(lat) {
  return Math.max(-85.05112878, Math.min(85.05112878, lat));
}

export function wrapLng(lng) {
  return ((((lng + 180) % 360) + 360) % 360) - 180;
}

export function latLngToWorld(lat, lng, zoom) {
  const scale = TILE_SIZE * Math.pow(2, zoom);
  const sinLat = Math.sin((clampLat(lat) * Math.PI) / 180);
  const x = ((lng + 180) / 360) * scale;
  const y = (0.5 - Math.log((1 + sinLat) / (1 - sinLat)) / (4 * Math.PI)) * scale;
  return { x, y };
}

export function worldToLatLng(x, y, zoom) {
  const scale = TILE_SIZE * Math.pow(2, zoom);
  const lng = wrapLng((x / scale) * 360 - 180);
  const n = Math.PI - (2 * Math.PI * y) / scale;
  const lat = clampLat((180 / Math.PI) * Math.atan(0.5 * (Math.exp(n) - Math.exp(-n))));
  return { lat, lng };
}

export function osmLink(lat, lng, zoom = 16) {
  const la = Number(lat).toFixed(6);
  const lo = Number(lng).toFixed(6);
  return `https://www.openstreetmap.org/?mlat=${la}&mlon=${lo}#map=${zoom}/${la}/${lo}`;
}

export function formatLocationPin(lat, lng, note = "") {
  const base = `Delivery location: ${osmLink(lat, lng, 16)}`;
  const cleanNote = String(note || "").trim();
  return cleanNote ? `${base}\nNote: ${cleanNote}` : base;
}

const PIN_RE = /https:\/\/www\.openstreetmap\.org\/\?mlat=(-?\d+(?:\.\d+)?)&mlon=(-?\d+(?:\.\d+)?)(?:#map=\d+\/[-\d.]+\/[-\d.]+)?/;

export function parseLocationPin(text) {
  if (!text || typeof text !== "string") return null;
  const match = text.match(PIN_RE);
  if (!match) return null;
  const lat = Number(match[1]);
  const lng = Number(match[2]);
  if (!Number.isFinite(lat) || !Number.isFinite(lng) || lat < -90 || lat > 90 || lng < -180 || lng > 180) {
    return null;
  }
  const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
  let note = "";
  for (const line of lines) {
    if (line.startsWith("Note:")) {
      note = line.slice(5).trim();
      break;
    }
  }
  return { lat, lng, url: osmLink(lat, lng, 16), note };
}

const BaseElement = globalThis.HTMLElement || class {};

const pickerBindings = new WeakMap();

function query(scope, selector) {
  return typeof scope?.querySelector === "function" ? scope.querySelector(selector) : null;
}

function queryAll(scope, selector) {
  if (typeof scope?.querySelectorAll !== "function") return [];
  return Array.from(scope.querySelectorAll(selector) || []);
}

function coordValue(input) {
  const text = String(input?.value ?? "").trim();
  if (!text) return null;
  const value = Number(text);
  return Number.isFinite(value) ? value : null;
}

function isHiddenInput(input) {
  return String(input?.type || "").toLowerCase() === "hidden" ||
    input?.hidden === true ||
    (typeof input?.hasAttribute === "function" && input.hasAttribute("hidden"));
}

function setInputName(input, name) {
  if (!isHiddenInput(input)) return;
  input.name = name;
  input.setAttribute?.("name", name);
}

function removeInputName(input) {
  if (!isHiddenInput(input)) return;
  if (typeof input.removeAttribute === "function") {
    input.removeAttribute("name");
    return;
  }
  try {
    delete input.name;
  } catch {
    input.name = "";
  }
}

function detailFrom(source) {
  if (source && typeof source === "object" && "detail" in source) return source.detail;
  return source;
}

/**
 * Binds an <ui-osm-map> to latitude/longitude inputs. The binding works for
 * plain [data-osm-lat]/[data-osm-lng] fields and for the hidden search fields
 * inside <ui-service-location>. It is also safe to use alongside the map's own
 * geolocation control.
 */
export class UIOsmPicker {
  constructor(root, options = {}) {
    this.root = root || globalThis.document;
    this.map = options.map || query(this.root, "ui-osm-map");
    this.latInput = options.latInput || query(this.root, "[data-osm-lat], [data-service-lat]");
    this.lngInput = options.lngInput || query(this.root, "[data-osm-lng], [data-service-lng]");
    this.latName = options.latName || "lat";
    this.lngName = options.lngName || "lng";
    this.clearButtons = options.clearButtons
      ? Array.from(options.clearButtons)
      : options.clearButton
        ? [options.clearButton]
        : queryAll(this.root, "[data-osm-clear]");
    this._listeners = [];
    this._bound = false;
  }

  bind() {
    if (this._bound) return this;
    if (!this.map || !this.latInput || !this.lngInput) return null;
    const existing = pickerBindings.get(this.map);
    if (existing) return existing;

    this._onMapChange = (event) => this.syncFromMap(event);
    this._onInput = (event) => this.syncFromInputs(event);
    this._listen(this.map, "change", this._onMapChange);
    this._listen(this.latInput, "input", this._onInput);
    this._listen(this.latInput, "change", this._onInput);
    this._listen(this.lngInput, "input", this._onInput);
    this._listen(this.lngInput, "change", this._onInput);
    for (const button of this.clearButtons) {
      this._listen(button, "click", (event) => {
        event?.preventDefault?.();
        const removeName = typeof button.hasAttribute === "function" && button.hasAttribute("data-clear-name");
        this.clear({ removeName });
      });
    }

    this._bound = true;
    pickerBindings.set(this.map, this);
    return this;
  }

  syncFromMap(source) {
    const detail = detailFrom(source) || { lat: this.map?.lat, lng: this.map?.lng };
    const lat = coordValue({ value: detail?.lat });
    const lng = coordValue({ value: detail?.lng });
    if (lat === null || lng === null) return false;
    if (!this._suppressInputEcho) {
      this.latInput.value = lat.toFixed(6);
      this.lngInput.value = lng.toFixed(6);
    }
    setInputName(this.latInput, this.latName);
    setInputName(this.lngInput, this.lngName);
    this._setStatus("Map pin set.");
    return true;
  }

  syncFromInputs(event) {
    const lat = coordValue(this.latInput);
    const lng = coordValue(this.lngInput);
    if (lat === null || lng === null || typeof this.map?.setPin !== "function") return false;
    const active = typeof document !== "undefined" ? document.activeElement : null;
    this._suppressInputEcho = event?.type === "input" &&
      (active === this.latInput || active === this.lngInput);
    try {
      this.map.setPin(lat, lng, true);
    } finally {
      this._suppressInputEcho = false;
    }
    this._setStatus("Map pin set.");
    return true;
  }

  clear({ removeName = false } = {}) {
    this.latInput.value = "";
    this.lngInput.value = "";
    if (removeName) {
      removeInputName(this.latInput);
      removeInputName(this.lngInput);
    }
    this.map?.clearPin?.();
    this._setStatus("Map pin cleared.");
    return this;
  }

  disconnect() {
    for (const { target, type, handler } of this._listeners) {
      target.removeEventListener?.(type, handler);
    }
    this._listeners = [];
    if (this._bound && pickerBindings.get(this.map) === this) pickerBindings.delete(this.map);
    this._bound = false;
  }

  destroy() {
    this.disconnect();
  }

  _listen(target, type, handler) {
    if (typeof target?.addEventListener !== "function") return;
    target.addEventListener(type, handler);
    this._listeners.push({ target, type, handler });
  }

  _setStatus(message) {
    const status = query(this.root, "[data-map-status]");
    if (status) status.textContent = message;
  }
}

export function bindOsmPicker(root, options = {}) {
  return new UIOsmPicker(root, options).bind();
}

export class UIOsmPickerElement extends BaseElement {
  connectedCallback() {
    this._picker = bindOsmPicker(this);
  }

  disconnectedCallback() {
    this._picker?.destroy?.();
    this._picker = null;
  }
}

export class UIOsmMap extends BaseElement {
  connectedCallback() {
    if (this._built) return;
    this._built = true;
    this._lat = Number(this.getAttribute("lat"));
    this._lng = Number(this.getAttribute("lng"));
    if (!Number.isFinite(this._lat)) this._lat = DEFAULT_LAT;
    if (!Number.isFinite(this._lng)) this._lng = DEFAULT_LNG;
    this._zoom = Math.max(MIN_ZOOM, Math.min(MAX_ZOOM, Number(this.getAttribute("zoom")) || DEFAULT_ZOOM));
    this._centerLat = this._lat;
    this._centerLng = this._lng;
    this._pinned = true;

    this.classList.add("osm-map");
    if (!this.hasAttribute("role")) this.setAttribute("role", "region");
    if (!this.hasAttribute("aria-label")) {
      this.setAttribute("aria-label", this.hasAttribute("readonly") ? "Location map" : "Choose a location on the map");
    }
    this.tiles = document.createElement("div");
    this.tiles.className = "osm-map__tiles";
    this.pin = document.createElement("div");
    this.pin.className = "osm-map__pin";
    this.pin.setAttribute("aria-hidden", "true");
    this.attribution = document.createElement("a");
    this.attribution.className = "osm-map__attr";
    this.attribution.href = "https://www.openstreetmap.org/copyright";
    this.attribution.target = "_blank";
    this.attribution.rel = "noopener noreferrer";
    this.attribution.textContent = "© OpenStreetMap";
    this.append(this.tiles, this.pin, this.attribution);

    if (!this.hasAttribute("readonly")) {
      this._initControls();
      this._initPointer();
    }
    this._ro = new ResizeObserver(() => this.render());
    this._ro.observe(this);
    this.render();
  }

  disconnectedCallback() {
    this._ro?.disconnect();
  }

  get lat() { return this._lat; }
  get lng() { return this._lng; }

  setPin(lat, lng, recenter = true) {
    if (!Number.isFinite(lat) || !Number.isFinite(lng)) return;
    this._lat = clampLat(lat);
    this._lng = wrapLng(lng);
    this._pinned = true;
    if (recenter) {
      this._centerLat = this._lat;
      this._centerLng = this._lng;
    }
    this.setAttribute("lat", this._lat.toFixed(6));
    this.setAttribute("lng", this._lng.toFixed(6));
    this.render();
    this.dispatchEvent(new CustomEvent("change", { detail: { lat: this._lat, lng: this._lng }, bubbles: true }));
  }

  clearPin() {
    this._pinned = false;
    if (this.pin) {
      this.pin.hidden = true;
      this.pin.setAttribute?.("hidden", "");
    }
    this.removeAttribute?.("lat");
    this.removeAttribute?.("lng");
    this.render();
    return this;
  }

  refresh() {
    this.render();
  }

  _initControls() {
    const controls = document.createElement("div");
    controls.className = "osm-map__controls";
    const zoomIn = document.createElement("button");
    zoomIn.type = "button";
    zoomIn.className = "btn btn-secondary btn-icon btn-sm";
    zoomIn.textContent = "+";
    zoomIn.setAttribute("aria-label", "Zoom in");
    zoomIn.addEventListener("click", (e) => {
      e.stopPropagation();
      if (this._zoom < MAX_ZOOM) { this._zoom++; this.render(); }
    });

    const zoomOut = document.createElement("button");
    zoomOut.type = "button";
    zoomOut.className = "btn btn-secondary btn-icon btn-sm";
    zoomOut.textContent = "−";
    zoomOut.setAttribute("aria-label", "Zoom out");
    zoomOut.addEventListener("click", (e) => {
      e.stopPropagation();
      if (this._zoom > MIN_ZOOM) { this._zoom--; this.render(); }
    });
    controls.append(zoomIn, zoomOut);

    if ("geolocation" in navigator) {
      const locate = document.createElement("button");
      locate.type = "button";
      locate.className = "btn btn-secondary btn-sm";
      locate.textContent = "My location";
      locate.addEventListener("click", (e) => {
        e.stopPropagation();
        locate.disabled = true;
        navigator.geolocation.getCurrentPosition(
          (pos) => {
            locate.disabled = false;
            this._zoom = 16;
            this.setPin(pos.coords.latitude, pos.coords.longitude, true);
          },
          () => { locate.disabled = false; },
          { enableHighAccuracy: true, timeout: 8000, maximumAge: 60000 },
        );
      });
      controls.append(locate);
    }
    this.append(controls);
  }

  _initPointer() {
    let dragging = false;
    let moved = false;
    let startX = 0;
    let startY = 0;
    let startWorld = null;

    this.addEventListener("pointerdown", (e) => {
      if (e.target.closest(".osm-map__controls, .osm-map__attr")) return;
      dragging = true;
      moved = false;
      startX = e.clientX;
      startY = e.clientY;
      startWorld = latLngToWorld(this._centerLat, this._centerLng, this._zoom);
      this.setPointerCapture?.(e.pointerId);
    });

    this.addEventListener("pointermove", (e) => {
      if (!dragging || !startWorld) return;
      const dx = e.clientX - startX;
      const dy = e.clientY - startY;
      if (Math.hypot(dx, dy) > 4) moved = true;
      if (!moved) return;
      const next = worldToLatLng(startWorld.x - dx, startWorld.y - dy, this._zoom);
      this._centerLat = next.lat;
      this._centerLng = next.lng;
      this.render();
    });

    const end = (e) => {
      if (!dragging) return;
      dragging = false;
      if (!moved) {
        const rect = this.getBoundingClientRect();
        const centerWorld = latLngToWorld(this._centerLat, this._centerLng, this._zoom);
        const px = e.clientX - rect.left - rect.width / 2;
        const py = e.clientY - rect.top - rect.height / 2;
        const picked = worldToLatLng(centerWorld.x + px, centerWorld.y + py, this._zoom);
        this.setPin(picked.lat, picked.lng, false);
      }
    };
    this.addEventListener("pointerup", end);
    this.addEventListener("pointercancel", () => { dragging = false; });
  }

  render() {
    const width = this.clientWidth || 320;
    const height = this.clientHeight || 200;
    const center = latLngToWorld(this._centerLat, this._centerLng, this._zoom);
    const topLeftX = center.x - width / 2;
    const topLeftY = center.y - height / 2;
    const maxTile = Math.pow(2, this._zoom);
    const minTX = Math.floor(topLeftX / TILE_SIZE);
    const maxTX = Math.floor((topLeftX + width) / TILE_SIZE);
    const minTY = Math.max(0, Math.floor(topLeftY / TILE_SIZE));
    const maxTY = Math.min(maxTile - 1, Math.floor((topLeftY + height) / TILE_SIZE));

    this.tiles.replaceChildren();
    for (let tx = minTX; tx <= maxTX; tx++) {
      const wrappedX = ((tx % maxTile) + maxTile) % maxTile;
      for (let ty = minTY; ty <= maxTY; ty++) {
        const img = document.createElement("img");
        img.alt = "";
        img.draggable = false;
        img.loading = "lazy";
        img.src = `https://tile.openstreetmap.org/${this._zoom}/${wrappedX}/${ty}.png`;
        img.style.left = `${Math.round(tx * TILE_SIZE - topLeftX)}px`;
        img.style.top = `${Math.round(ty * TILE_SIZE - topLeftY)}px`;
        this.tiles.append(img);
      }
    }

    this.pin.hidden = !this._pinned;
    if (this._pinned) this.pin.removeAttribute?.("hidden");
    else this.pin.setAttribute?.("hidden", "");
    const pinWorld = latLngToWorld(this._lat, this._lng, this._zoom);
    this.pin.style.left = `${Math.round(pinWorld.x - topLeftX)}px`;
    this.pin.style.top = `${Math.round(pinWorld.y - topLeftY)}px`;
  }
}
