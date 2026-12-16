// Sets data-theme before first paint, the same way src/lib/theme.ts does: the stored choice, else the system setting.
(function () {
  var theme;
  try {
    theme = localStorage.getItem("appearance");
  } catch (e) {}
  if (theme !== "dark" && theme !== "light") {
    theme = window.matchMedia && window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
  }
  document.documentElement.setAttribute("data-theme", theme);
})();
