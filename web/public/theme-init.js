// Applies the saved theme preference ("light", "dark" or "system") before the first paint.
// Loaded as an external script because the Content-Security-Policy forbids inline scripts.
// Keep in sync with src/lib/theme.ts (same storage key and values).
(function () {
  var pref = "system";
  try {
    var saved = window.localStorage.getItem("em-theme");
    if (saved === "light" || saved === "dark") pref = saved;
  } catch {
    // storage unavailable: follow the system
  }
  var dark = pref === "dark" || (pref === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  document.documentElement.setAttribute("data-theme", dark ? "dark" : "light");
})();
