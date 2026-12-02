(function () {
  try {
    var t = localStorage.getItem('diy-theme');
    if (t === 'light' || t === 'dark') {
      document.documentElement.dataset.theme = t;
    }
  } catch (e) {}
})();
