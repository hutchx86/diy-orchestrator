(function () {
  try {
    var t = localStorage.getItem('diy-theme');
    if (t === 'light' || t === 'dark') {
      document.documentElement.dataset.theme = t;
    }
    var a = localStorage.getItem('diy-accent');
    if (a === 'indigo' || a === 'turquoise' || a === 'green' || a === 'yellow' || a === 'pink') {
      document.documentElement.dataset.accent = a;
    }
  } catch (e) {}
})();
