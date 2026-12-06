const BaseElement = globalThis.HTMLElement || class {};

// <ui-product-gallery> upgrades a server-rendered hero image and thumbnail
// strip. The thumbnail links still work as plain image links without
// JavaScript; this element swaps the hero in place when it is available.
export class UIProductGallery extends BaseElement {
  connectedCallback() {
    this.disconnectedCallback();

    this.hero = this.querySelector("[data-gallery-hero]") || this.querySelector(".detail__media img");
    this.thumbs = Array.from(this.querySelectorAll(".detail__thumb"));
    if (!this.hero || this.thumbs.length === 0) return;

    this.onThumbClick = (event) => this.clickThumb(event);
    this.onThumbKeydown = (event) => this.keyThumb(event);
    for (const thumb of this.thumbs) {
      thumb.addEventListener("click", this.onThumbClick);
      thumb.addEventListener("keydown", this.onThumbKeydown);
    }
  }

  disconnectedCallback() {
    for (const thumb of this.thumbs || []) {
      thumb.removeEventListener("click", this.onThumbClick);
      thumb.removeEventListener("keydown", this.onThumbKeydown);
    }
    this.hero = null;
    this.thumbs = [];
    this.onThumbClick = null;
    this.onThumbKeydown = null;
  }

  clickThumb(event) {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    if (event.button !== undefined && event.button !== 0) return;
    const thumb = this.thumbFor(event);
    if (!thumb) return;
    event.preventDefault();
    this.activate(thumb);
  }

  keyThumb(event) {
    const thumb = this.thumbFor(event);
    const index = this.thumbs.indexOf(thumb);
    if (index < 0) return;

    let next = null;
    if (event.key === "ArrowRight") {
      next = this.thumbs[(index + 1) % this.thumbs.length];
    } else if (event.key === "ArrowLeft") {
      next = this.thumbs[(index - 1 + this.thumbs.length) % this.thumbs.length];
    } else if (event.key === "Home") {
      next = this.thumbs[0];
    } else if (event.key === "End") {
      next = this.thumbs[this.thumbs.length - 1];
    }
    if (!next) return;

    event.preventDefault();
    this.activate(next, { focus: true });
  }

  thumbFor(event) {
    const current = event.currentTarget;
    if (current && typeof current.classList?.contains === "function" && current.classList.contains("detail__thumb")) {
      return current;
    }
    return event.target?.closest?.(".detail__thumb") || null;
  }

  activate(thumb, { focus = false } = {}) {
    const image = thumb.querySelector?.("img");
    const source = image?.getAttribute?.("src") || image?.src ||
      thumb.getAttribute?.("href") || thumb.href || "";
    const alt = image
      ? (image.getAttribute?.("alt") ?? image.alt ?? "")
      : (thumb.getAttribute?.("aria-label") || "");

    if (source) this.hero.setAttribute("src", source);
    this.hero.setAttribute("alt", alt);

    for (const item of this.thumbs) {
      if (item === thumb) {
        item.setAttribute("aria-current", "true");
      } else {
        item.removeAttribute("aria-current");
      }
    }

    if (focus) thumb.focus?.({ preventScroll: true });
  }
}
