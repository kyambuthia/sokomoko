import { icon } from "./core.js";

function currentDocument() {
  return typeof document === "undefined" ? null : document;
}

function systemDarkQuery() {
  const matchMedia = typeof globalThis.window?.matchMedia === "function"
    ? globalThis.window.matchMedia.bind(globalThis.window)
    : typeof globalThis.matchMedia === "function"
      ? globalThis.matchMedia.bind(globalThis)
      : null;
  return matchMedia?.("(prefers-color-scheme: dark)") ?? null;
}

function explicitTheme() {
  const theme = currentDocument()?.documentElement?.dataset?.theme;
  return theme === "light" || theme === "dark" ? theme : "";
}

// Keeps browser chrome in step with the page theme. Without an explicit choice
// the media-specific metas stay static and any plain meta follows the OS.
export function syncThemeColor() {
  const doc = currentDocument();
  if (!doc?.querySelectorAll) return;
  const explicit = explicitTheme();
  const dark = explicit ? explicit === "dark" : systemDarkQuery()?.matches === true;
  doc.querySelectorAll('meta[name="theme-color"]').forEach((meta) => {
    let color = "";
    if (explicit) {
      color = dark ? "#000000" : "#ffffff";
    } else {
      const media = String(meta.getAttribute?.("media") ?? meta.media ?? "");
      if (/prefers-color-scheme\s*:\s*light/i.test(media)) color = "#ffffff";
      else if (/prefers-color-scheme\s*:\s*dark/i.test(media)) color = "#000000";
      else if (!media.trim()) color = dark ? "#000000" : "#ffffff";
    }
    if (color) meta.setAttribute?.("content", color);
  });
}

// <ui-theme-toggle><button class="btn btn-icon">…</button></ui-theme-toggle>
// Switches between light and dark and remembers the choice.
export class UIThemeToggle extends HTMLElement {
  connectedCallback() {
    this.button = this.querySelector("button");
    this.darkQuery = systemDarkQuery();
    this.onSystemThemeChange = () => {
      if (explicitTheme()) return;
      syncThemeColor();
      this.render();
    };
    this.darkQuery?.addEventListener?.("change", this.onSystemThemeChange);
    syncThemeColor();
    if (!this.button) return;
    this.button.addEventListener("click", () => this.toggle());
    this.render();
  }

  disconnectedCallback() {
    this.darkQuery?.removeEventListener?.("change", this.onSystemThemeChange);
    this.darkQuery = null;
    this.onSystemThemeChange = null;
  }

  current() {
    const explicit = explicitTheme();
    if (explicit) return explicit;
    const query = this.darkQuery ?? systemDarkQuery();
    return query?.matches ? "dark" : "light";
  }

  toggle() {
    const next = this.current() === "dark" ? "light" : "dark";
    currentDocument().documentElement.dataset.theme = next;
    try {
      localStorage.setItem("sokomoko-theme", next);
    } catch {
      // The choice still applies to this page.
    }
    syncThemeColor();
    currentDocument().querySelectorAll("ui-theme-toggle").forEach((el) => el.render());
  }

  render() {
    if (!this.button) return;
    const dark = this.current() === "dark";
    this.button.replaceChildren(icon(dark ? "sun" : "moon"));
    this.button.setAttribute("aria-label", dark ? "Use light appearance" : "Use dark appearance");
  }
}
