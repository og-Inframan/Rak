// Applies the theme a person chose before the page paints, so a dark page never
// flashes light. "system", or nothing kept, follows the device. A file of its
// own rather than an inline script, so the page's CSP needs no hash.
(function () {
  try {
    var t = localStorage.getItem('rak-theme');
    if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  } catch (e) {
    /* storage refused: follow the device */
  }
})();
