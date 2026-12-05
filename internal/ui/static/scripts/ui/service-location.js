// Progressive enhancement for optional browser geolocation on /services.
// Server-rendered area and radius_km filtering works without JavaScript.
import { bindOsmPicker } from "./osm-map.js";

export class UIServiceLocation extends HTMLElement {
  connectedCallback() {
    if (this._ready) return;
    this._ready = true;
    const form = this.querySelector("form");
    const button = this.querySelector("[data-use-location]");
    const latInput = this.querySelector("[data-service-lat]");
    const lngInput = this.querySelector("[data-service-lng]");
    // The picker is independent of geolocation: a map still works when the
    // browser has no geolocation API or the user declines permission.
    const picker = bindOsmPicker(this, { latInput, lngInput });
    if (!form || !button || !latInput || !lngInput) return;

    const areaInput = form.querySelector('input[name="area"]');
    const radiusSelect = form.querySelector('select[name="radius_km"]');
    const status = this.querySelector("[data-location-status]");

    if (areaInput) {
      areaInput.addEventListener("input", () => {
        if (picker) {
          picker.clear({ removeName: true });
        } else {
          latInput.removeAttribute("name");
          latInput.value = "";
          lngInput.removeAttribute("name");
          lngInput.value = "";
        }
      });
    }

    const geolocation = globalThis.navigator?.geolocation;
    if (!geolocation) return;
    button.hidden = false;

    button.addEventListener("click", () => {
      button.disabled = true;
      button.setAttribute("aria-busy", "true");
      if (status) status.textContent = "Checking your location…";
      geolocation.getCurrentPosition(
        (pos) => {
          latInput.name = "lat";
          latInput.value = pos.coords.latitude.toFixed(6);
          lngInput.name = "lng";
          lngInput.value = pos.coords.longitude.toFixed(6);
          picker?.syncFromInputs();
          if (radiusSelect && !radiusSelect.value) radiusSelect.value = "10";
          if (form.requestSubmit) form.requestSubmit();
          else form.submit();
        },
        () => {
          button.disabled = false;
          button.removeAttribute("aria-busy");
          if (status) status.textContent = "Location unavailable. Enter a neighbourhood or town instead.";
        },
        { enableHighAccuracy: false, timeout: 8000, maximumAge: 300000 },
      );
    });
  }
}
