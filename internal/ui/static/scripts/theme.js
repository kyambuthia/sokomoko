// Applies a saved light or dark preference before first paint. Loaded as a
// blocking external script because the Content-Security-Policy forbids inline
// scripts. Without a saved choice the page follows the system setting.
(() => {
  let theme;
  try {
    theme = localStorage.getItem("sokomoko-theme");
  } catch {
    // Storage can be unavailable in private mode.
    return;
  }
  if (theme !== "light" && theme !== "dark") return;
  if (typeof document === "undefined") return;
  document.documentElement.dataset.theme = theme;
  const color = theme === "dark" ? "#000000" : "#ffffff";
  document.querySelectorAll?.('meta[name="theme-color"]')?.forEach((meta) => {
    meta.setAttribute("content", color);
  });
})();
