// Sokomoko component library entry point. Loaded as a module from the base
// layout; every component enhances server-rendered HTML that already works
// without JavaScript. See docs/design.md for the catalogue.
import { UIAddToCart, UICartBadge, UICartLine } from "./ui/cart.js";
import { UIBookingAvailability } from "./ui/booking-availability.js";
import { UIConfirm } from "./ui/confirm.js";
import { UIOrderForm, UIOrderProgress, UIPaymentStatus } from "./ui/order.js";
import { UIPassword } from "./ui/password.js";
import { UIQuantity } from "./ui/quantity.js";
import { UISearch } from "./ui/search.js";
import { UIServiceLocation } from "./ui/service-location.js";
import { UISplatViewer } from "./ui/splat-viewer.js";
import { UIThemeToggle } from "./ui/theme-toggle.js";
import { UIEncryptedChat } from "./ui/encrypted-chat.js";
import { UIMessages } from "./ui/messages.js";
import { UILiveRegion } from "./ui/live.js";
import { UIRailToggle, revealCurrentChip, revealCurrentNav } from "./ui/nav.js";
import { toast } from "./ui/core.js";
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
  "ui-password": UIPassword,
  "ui-payment-status": UIPaymentStatus,
  "ui-quantity": UIQuantity,
  "ui-rail-toggle": UIRailToggle,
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

const revealNav = () => {
  document.querySelectorAll(".ws-nav").forEach(revealCurrentNav);
  document.querySelectorAll(".chips").forEach(revealCurrentChip);
};
if (document.readyState === "loading") {
  document.addEventListener("DOMContentLoaded", revealNav, { once: true });
} else {
  revealNav();
}
window.addEventListener("resize", revealNav);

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
