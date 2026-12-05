// Layout enhancements that depend on rendered dimensions. They run on page
// load, after components add markup, and after live regions replace content.

// Centre the selected filter chip when the row is wider than its viewport.
export function revealCurrentChip(chips) {
  const current = chips.querySelector('[aria-current="page"]');
  if (!current || chips.scrollWidth <= chips.clientWidth) return;
  const chip = current.getBoundingClientRect();
  const row = chips.getBoundingClientRect();
  const chipLeft = chip.left - row.left + chips.scrollLeft;
  const centered = chipLeft - (chips.clientWidth - chip.width) / 2;
  chips.scrollLeft = Math.max(0, centered);
}

// A wide table scrolls horizontally. Make the region focusable so keyboard
// users can scroll it, and name the region for screen readers.
export function markScrollableTable(wrap) {
  if (wrap.scrollWidth > wrap.clientWidth + 1) {
    wrap.tabIndex = 0;
    if (!wrap.hasAttribute("role")) wrap.setAttribute("role", "region");
    if (!wrap.hasAttribute("aria-label")) wrap.setAttribute("aria-label", "Scrollable table");
    return;
  }
  wrap.removeAttribute("tabindex");
  if (wrap.getAttribute("role") === "region") wrap.removeAttribute("role");
  if (wrap.getAttribute("aria-label") === "Scrollable table") wrap.removeAttribute("aria-label");
}

// Scroll cues let CSS fade the edge that still has content behind it, so a
// clipped chip row or table looks scrollable instead of broken.
export function markScrollCue(element) {
  const max = element.scrollWidth - element.clientWidth;
  const scrollable = max > 1;
  element.classList.toggle("is-scrollable", scrollable);
  element.classList.toggle("can-scroll-start", scrollable && element.scrollLeft > 1);
  element.classList.toggle("can-scroll-end", scrollable && element.scrollLeft < max - 1);
}

function bindScrollCue(element) {
  markScrollCue(element);
  if (element.dataset.scrollCue === "true") return;
  element.dataset.scrollCue = "true";
  element.addEventListener("scroll", () => markScrollCue(element), { passive: true });
}

// Native selects show the chosen option inside a narrow action cell. Keep the
// username visible and move the longer counts into the option's title and
// accessible name, where they are still available on hover or to a screen
// reader.
export function compactActionSelects(root = document) {
  root.querySelectorAll(".table .actions select").forEach((select) => {
    for (const option of select.options) {
      if (option.dataset.compactLabel === "true") continue;
      if (!option.value) {
        if (!/courier/i.test(option.textContent)) continue;
        option.title = option.textContent;
        option.setAttribute("aria-label", option.textContent);
        option.textContent = "Courier";
        option.dataset.compactLabel = "true";
        continue;
      }
      if (!option.textContent.includes(" · ")) continue;
      const full = option.textContent;
      option.title = full;
      option.setAttribute("aria-label", full);
      option.textContent = full.split(" · ")[0];
      option.dataset.compactLabel = "true";
    }
  });
}

// enhanceLayout updates every chip row and table under root (the document by
// default). Components call it with their own subtree after changing markup.
export function enhanceLayout(root = document) {
  root.querySelectorAll(".chips").forEach((chips) => {
    revealCurrentChip(chips);
    bindScrollCue(chips);
  });
  root.querySelectorAll(".table-wrap").forEach((wrap) => {
    markScrollableTable(wrap);
    bindScrollCue(wrap);
  });
  compactActionSelects(root);
}
