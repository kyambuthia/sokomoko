// <ui-live-region interval="20000">
//   <a class="live-status" data-live-status href="">Live</a>
// </ui-live-region>
//
// Re-fetches the current page and swaps every element marked with data-live.
// Server-rendered content stays in place, so the page still works without
// JavaScript. Editing pauses refreshes so a form is never replaced mid-entry.
// Client-rendered relative timestamps differ from the server fallback text even
// when the underlying datetime is unchanged. Compare a stable form so polling
// does not replace (or announce) identical content.
import { enhanceLayout } from "./layout.js";

export function stableLiveHTML(html) {
  return html
    .replace(/<ui-relative-time\b([^>]*)>[\s\S]*?<\/ui-relative-time>/g, "<ui-relative-time$1></ui-relative-time>")
    .replace(/<ui-countdown\b([^>]*)>[\s\S]*?<\/ui-countdown>/g, "<ui-countdown$1></ui-countdown>");
}

export class UILiveRegion extends HTMLElement {
  connectedCallback() {
    clearInterval(this.timer);
    clearInterval(this.clock);
    this.generation = (this.generation || 0) + 1;
    this.connected = true;
    this.pending = false;
    this.failed = false;
    this.touchedAt = 0;
    this.lastUpdated = Date.now();
    this.interval = Math.max(5000, Number(this.getAttribute("interval")) || 20000);
    this.status = this.querySelector("[data-live-status]") || document.querySelector("[data-live-status]");
    this.targets = [...document.querySelectorAll("[data-live]")];
    this.announcer = document.createElement("span");
    this.announcer.className = "sr-only";
    this.announcer.setAttribute("role", "status");
    this.announcer.setAttribute("aria-live", "polite");
    this.append(this.announcer);
    this.bindStatus();
    this.render();
    this.timer = setInterval(() => this.refresh(), this.interval);
    this.clock = setInterval(() => this.render(), 1000);
    this.onVisibility = () => {
      if (!document.hidden) this.refresh();
    };
    this.onEdit = () => {
      this.touchedAt = Date.now();
      this.render();
    };
    document.addEventListener("visibilitychange", this.onVisibility);
    for (const target of this.targets) {
      target.addEventListener("input", this.onEdit);
      target.addEventListener("change", this.onEdit);
    }
  }

  disconnectedCallback() {
    clearInterval(this.timer);
    clearInterval(this.clock);
    this.connected = false;
    this.generation = (this.generation || 0) + 1;
    document.removeEventListener("visibilitychange", this.onVisibility);
    for (const target of this.targets || []) {
      target.removeEventListener("input", this.onEdit);
      target.removeEventListener("change", this.onEdit);
    }
  }

  bindStatus() {
    if (!this.status || this.status.tagName !== "A") return;
    this.status.addEventListener("click", (event) => {
      event.preventDefault();
      this.refresh();
    });
  }

  busy() {
    if (document.hidden) return true;
    if (this.touchedAt && Date.now() - this.touchedAt < 15000) return true;
    return this.targets.some((target) => (
      target.contains(document.activeElement) || target.querySelector("details[open]")
    ));
  }

  async refresh() {
    if (!this.connected || this.pending || this.busy()) {
      this.render();
      return;
    }
    const generation = this.generation;
    this.pending = true;
    try {
      const response = await fetch(location.href, {
        credentials: "same-origin",
        headers: { Accept: "text/html" },
        cache: "no-store",
      });
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      const incoming = new DOMParser().parseFromString(await response.text(), "text/html");
      let changed = false;
      for (const target of this.targets) {
        const key = target.getAttribute("data-live");
        const next = key ? incoming.querySelector(`[data-live="${key}"]`) : null;
        if (!next || stableLiveHTML(next.innerHTML) === stableLiveHTML(target.innerHTML)) continue;
        const scrolls = [...target.querySelectorAll(".table-wrap")].map((wrap) => wrap.scrollLeft);
        target.innerHTML = next.innerHTML;
        target.querySelectorAll(".table-wrap").forEach((wrap, index) => {
          if (scrolls[index]) wrap.scrollLeft = Math.min(scrolls[index], wrap.scrollWidth - wrap.clientWidth);
        });
        enhanceLayout(target);
        changed = true;
      }
      if (changed && this.announcer) this.announcer.textContent = "Page updated";
      if (generation !== this.generation) return;
      this.failed = false;
      this.lastUpdated = Date.now();
    } catch {
      if (generation === this.generation) this.failed = true;
    } finally {
      if (generation === this.generation) this.pending = false;
      this.render();
    }
  }

  render() {
    if (!this.status) return;
    const busy = this.busy();
    let state = "current";
    let label = "Live · updated just now";
    if (this.failed) {
      state = "stale";
      label = "Live updates paused · reconnecting";
    } else if (busy) {
      state = "paused";
      label = "Live updates paused";
    } else {
      const seconds = Math.floor((Date.now() - this.lastUpdated) / 1000);
      if (seconds >= 10) label = `Live · updated ${seconds}s ago`;
    }
    this.status.dataset.state = state;
    this.status.textContent = label;
  }
}
