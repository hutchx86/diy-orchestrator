(function () {
  var root = document.documentElement;
  var btn = document.getElementById('theme-toggle');
  if (!btn) return;

  function label() {
    btn.title = root.dataset.theme === 'dark' ? 'Switch to light' : 'Switch to dark';
  }

  btn.addEventListener('click', function () {
    var next = root.dataset.theme === 'dark' ? 'light' : 'dark';
    root.dataset.theme = next;
    try { localStorage.setItem('diy-theme', next); } catch (e) {}
    label();
  });

  label();
})();
