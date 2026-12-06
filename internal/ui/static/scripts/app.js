// Sokomoko component library entry point. Loaded as a module from the base
// layout; every component enhances server-rendered HTML that already works
// without JavaScript. See docs/design.md for the catalogue.
import { UIAddToCart, UICartBadge, UICartLine } from "./ui/cart.js";
import { UIBookingAvailability } from "./ui/booking-availability.js";
import { UIConfirm } from "./ui/confirm.js";
import { UIOrderForm, UIOrderProgress, UIPaymentStatus } from "./ui/order.js";
import { UIPassword } from "./ui/password.js";
import { UIProductGallery } from "./ui/product-gallery.js";
import { UIQuantity } from "./ui/quantity.js";
import { UISearch } from "./ui/search.js";
import { UIServiceLocation } from "./ui/service-location.js";
import { UISplatViewer } from "./ui/splat-viewer.js";
import { UIThemeToggle } from "./ui/theme-toggle.js";
import { UIEncryptedChat } from "./ui/encrypted-chat.js";
import { UIMessages } from "./ui/messages.js";
import { UILiveRegion } from "./ui/live.js";
import { enhanceLayout } from "./ui/layout.js";
import { toast } from "./ui/core.js";
import { UIOsmMap, UIOsmPickerElement } from "./ui/osm-map.js";
import { UICategoryNav, UICharCounter, UICopy, UICountdown, UIRelativeTime, UITableFilter } from "./ui/widgets.js";

const components = {
  "ui-add-to-cart": UIAddToCart,
  "ui-cart-badge": UICartBadge,
  "ui-cart-line": UICartLine,
  "ui-booking-availability": UIBookingAvailability,
  "ui-category-nav": UICategoryNav,
  "ui-char-counter": UICharCounter,
  "ui-confirm": UIConfirm,
  "ui-copy": UICopy,
  "ui-countdown": UICountdown,
  "ui-order-form": UIOrderForm,
  "ui-messages": UIMessages,
 "ui-encrypted-chat": UIEncryptedChat,
  "ui-live-region": UILiveRegion,
  "ui-order-progress": UIOrderProgress,
  "ui-osm-map": UIOsmMap,
  "ui-osm-picker": UIOsmPickerElement,
  "ui-password": UIPassword,
  "ui-payment-status": UIPaymentStatus,
  "ui-product-gallery": UIProductGallery,
  "ui-quantity": UIQuantity,
  "ui-relative-time": UIRelativeTime,
  "ui-search": UISearch,
  "ui-service-location": UIServiceLocation,
  "ui-splat-viewer": UISplatViewer,
  "ui-table-filter": UITableFilter,
  "ui-theme-toggle": UIThemeToggle,
};

for (const [name, component] of Object.entries(components)) {
  if (!customElements.get(name)) customElements.define(name, component);
}

if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", () => enhanceLayout(), { once: true });
} else {
  enhanceLayout();
}
window.addEventListener("resize", () => enhanceLayout());
// Chip widths change once the web font swaps in, so re-centre after it loads.
document.fonts?.ready.then(() => enhanceLayout()).catch(() => {});

// Components that save through the API reload the server-rendered page. A
// one-shot session message replaces the flash a plain form post would set.
try {
  const message = sessionStorage.getItem("sokomoko:flash");
  if (message) {
    sessionStorage.removeItem("sokomoko:flash");
    toast(message, "success");
  }
} catch {
  // Storage can be blocked; the updated page still renders.
}

// Forms marked data-submit-once ignore repeat submissions, so a double tap
// cannot place an order twice.
document.addEventListener("submit", (event) => {
  const form = event.target;
  if (!(form instanceof HTMLFormElement) || !form.hasAttribute("data-submit-once") || event.defaultPrevented) return;
  if (form.dataset.submitted) {
    event.preventDefault();
    return;
  }
  form.dataset.submitted = "true";
  form.querySelectorAll('[type="submit"]').forEach((button) => button.setAttribute("aria-busy", "true"));
});

// Workspace bottom sheet: a trigger opens the <dialog>; the close button, a
// backdrop click and Escape (native) close it.
document.addEventListener("click", (event) => {
  const target = event.target;
  if (!(target instanceof Element)) return;
  if (target.closest("[data-print]")) {
    window.print();
    return;
  }
  const opener = target.closest("[data-sheet-open]");
  if (opener) {
    const sheet = document.getElementById(opener.getAttribute("data-sheet-open"));
    if (sheet instanceof HTMLDialogElement && !sheet.open) sheet.showModal();
    return;
  }
  if (target.closest("[data-sheet-close]")) {
    target.closest("dialog")?.close();
    return;
  }
  // Clicks on the backdrop target the dialog itself. Clicks inside its padding
  // also target the dialog, so compare against the visible sheet rectangle.
  if (target instanceof HTMLDialogElement && target.classList.contains("ws-sheet")) {
    const rect = target.getBoundingClientRect();
    const outside = event.clientX < rect.left || event.clientX > rect.right ||
      event.clientY < rect.top || event.clientY > rect.bottom;
    if (outside) target.close();
  }
});
