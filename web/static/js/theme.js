// Applies a saved light or dark choice before the page paints, so there is
// no flash. With nothing saved, CSS follows the system setting.
(function () {
  try {
    var t = localStorage.getItem("theme");
    if (t === "light" || t === "dark") document.documentElement.dataset.theme = t;
  } catch (e) {}
})();
