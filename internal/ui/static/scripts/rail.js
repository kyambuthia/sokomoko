// Apply the saved workspace rail label state before first paint.
try {
  if (localStorage.getItem("sokomoko-ws-rail") === "open") {
    document.documentElement.classList.add("ws-rail-open");
  }
} catch {
  // Storage can be blocked; the server-rendered closed rail remains.
}
