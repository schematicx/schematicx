// Sets data-theme before first paint; mirrors src/lib/theme.ts. A file because the CSP bars inline script.
(function () {
  var stored = null;
  try {
    stored = localStorage.getItem("factoryAppearance");
  } catch {
    // blocked storage leaves the default
  }
  var light = stored === "light" || (stored === "system" && matchMedia("(prefers-color-scheme: light)").matches);
  document.documentElement.dataset.theme = light ? "light" : "dark";
})();
