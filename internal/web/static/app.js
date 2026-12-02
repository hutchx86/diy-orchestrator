(function () {
  var root = document.documentElement;

  var btn = document.getElementById('theme-toggle');
  if (btn) {
    var label = function () {
      btn.title = root.dataset.theme === 'dark' ? 'Switch to light' : 'Switch to dark';
    };
    btn.addEventListener('click', function () {
      var next = root.dataset.theme === 'dark' ? 'light' : 'dark';
      root.dataset.theme = next;
      try { localStorage.setItem('diy-theme', next); } catch (e) {}
      label();
    });
    label();
  }

  document.querySelectorAll('[data-copy]').forEach(function (el) {
    el.addEventListener('click', function () {
      var value = el.getAttribute('data-copy') || '';
      if (!navigator.clipboard || !navigator.clipboard.writeText) return;
      navigator.clipboard.writeText(value).then(function () {
        var old = el.textContent;
        el.textContent = 'Copied';
        setTimeout(function () { el.textContent = old; }, 1500);
      });
    });
  });
})();
