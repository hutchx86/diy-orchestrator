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

  document.querySelectorAll('[data-confirm-source], [data-confirm-name]').forEach(function (input) {
    var form = input.form;
    if (!form) return;
    var submit = form.querySelector('button[type="submit"]');
    if (!submit) return;

    if (input.hasAttribute('data-confirm-name')) {
      var expected = input.getAttribute('data-confirm-name');
      var syncFixed = function () {
        submit.disabled = input.value.trim() !== expected;
      };
      input.addEventListener('input', syncFixed);
      syncFixed();
      return;
    }

    var source = form.querySelector('[name="' + input.getAttribute('data-confirm-source') + '"]');
    if (!source) return;
    var sync = function () {
      var opt = source.options[source.selectedIndex];
      var name = opt ? opt.getAttribute('data-name') : '';
      submit.disabled = !name || input.value.trim() !== name;
    };
    source.addEventListener('change', sync);
    input.addEventListener('input', sync);
    sync();
  });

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
