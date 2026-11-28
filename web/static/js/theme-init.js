// Applies the saved theme before first paint (classic script so it blocks rendering briefly).
// Only the theme name is stored in localStorage, never anything else.
(function () {
  try {
    var t = localStorage.getItem('envpin-theme');
    if (t === 'light' || t === 'dark') document.documentElement.setAttribute('data-theme', t);
  } catch (e) { /* storage unavailable: follow the system theme */ }
})();
