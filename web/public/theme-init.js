// Applies the saved theme preference ("light", "dark" or "system"), table density and motion
// preference before the first paint, so the page never flashes in the wrong theme or density.
// Loaded as an external script because the Content-Security-Policy forbids inline scripts.
// Keep in sync with src/lib/theme.ts and src/lib/prefs.ts (same storage keys and values).
(function () {
  var root = document.documentElement;
  var pref = "system";
  var density = "comfortable";
  var motion = "system";
  try {
    var saved = window.localStorage.getItem("em-theme");
    if (saved === "light" || saved === "dark") pref = saved;
    var prefs = JSON.parse(window.localStorage.getItem("em-prefs") || "{}");
    if (prefs && prefs.density === "compact") density = "compact";
    if (prefs && prefs.motion === "reduce") motion = "reduce";
  } catch {
    // storage unavailable or damaged: follow the system, defaults otherwise
  }
  var dark = pref === "dark" || (pref === "system" && window.matchMedia("(prefers-color-scheme: dark)").matches);
  root.setAttribute("data-theme", dark ? "dark" : "light");
  root.setAttribute("data-density", density);
  if (motion === "reduce") root.setAttribute("data-motion", "reduce");
})();
