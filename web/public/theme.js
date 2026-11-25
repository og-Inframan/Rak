// Applies the theme a person chose before the page paints, so a page never
// flashes the wrong one. RAK opens at night; "light" is the day market, and
// "system" follows the device. A file of its own rather than an inline
// script, so the page's CSP needs no hash.
(function () {
  var root = document.documentElement;
  var t = null;
  try {
    t = localStorage.getItem('rak-theme');
  } catch (e) {
    /* storage refused: night */
  }
  var media = window.matchMedia ? window.matchMedia('(prefers-color-scheme: light)') : null;
  function resolve() {
    if (t === 'light' || t === 'dark') return t;
    if (t === 'system') return media && media.matches ? 'light' : 'dark';
    return 'dark';
  }
  function apply() {
    var theme = resolve();
    if (theme === 'light') root.setAttribute('data-theme', 'light');
    else root.removeAttribute('data-theme');
    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', theme === 'light' ? '#f3f2ef' : '#0b0b0d');
  }
  apply();
  if (media && media.addEventListener) {
    media.addEventListener('change', function () {
      try {
        t = localStorage.getItem('rak-theme');
      } catch (e) {
        t = null;
      }
      if (t === 'system') apply();
    });
  }
})();
