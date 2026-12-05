// <ui-rail-toggle><button hidden>…<span class="ws-nav__flyout">Show labels</span></button></ui-rail-toggle>
// Expands the workspace icon rail into a labelled sidebar and remembers the
// choice. Without JavaScript the closed rail keeps its hover and focus labels.
export class UIRailToggle extends HTMLElement {
  connectedCallback() {
    this.button = this.querySelector("button");
    if (!this.button) return;
    this.flyout = this.button.querySelector(".ws-nav__flyout");
    this.button.hidden = false;
    this.button.addEventListener("click", () => this.toggle());
    this.sync();
  }

  open() {
    return document.documentElement.classList.contains("ws-rail-open");
  }

  toggle() {
    this.setOpen(!this.open());
  }

  setOpen(open) {
    document.documentElement.classList.toggle("ws-rail-open", open);
    try {
      if (open) {
        localStorage.setItem("sokomoko-ws-rail", "open");
      } else {
        localStorage.removeItem("sokomoko-ws-rail");
      }
    } catch {
      // The state still applies for this page.
    }
    this.sync();
  }

  sync() {
    if (!this.button) return;
    const open = this.open();
    this.button.setAttribute("aria-pressed", open ? "true" : "false");
    this.button.setAttribute("aria-label", open ? "Hide navigation labels" : "Show navigation labels");
    if (this.flyout) this.flyout.textContent = open ? "Hide labels" : "Show labels";
  }
}

// Centre the current item in a scrolling phone tab strip. On the desktop rail
// there is nothing to scroll, so the check is cheap and harmless.
export function revealCurrentNav(nav) {
  const list = nav.querySelector(".ws-nav__list");
  const current = list?.querySelector('[aria-current="page"]');
  if (!list || !current || list.scrollWidth <= list.clientWidth) return;
  const left = current.offsetLeft - (list.clientWidth - current.offsetWidth) / 2;
  list.scrollLeft = Math.max(0, left);
}

// The same treatment for filter chip rows, where the selected status can start
// off-screen after a server-rendered filter change.
export function revealCurrentChip(chips) {
  const current = chips.querySelector('[aria-current="page"]');
  if (!current || chips.scrollWidth <= chips.clientWidth) return;
  const left = current.offsetLeft - (chips.clientWidth - current.offsetWidth) / 2;
  chips.scrollLeft = Math.max(0, left);
}
