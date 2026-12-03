(function () {
  var root = document.documentElement;

  function initTheme() {
    var btn = document.getElementById('theme-toggle');
    if (!btn || btn.dataset.bound) return;
    btn.dataset.bound = '1';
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

  function initConfirm() {
    document.querySelectorAll('[data-confirm-source], [data-confirm-name]').forEach(function (input) {
      if (input.dataset.bound) return;
      input.dataset.bound = '1';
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
  }

  function initCopy() {
    document.querySelectorAll('[data-copy]').forEach(function (el) {
      if (el.dataset.bound) return;
      el.dataset.bound = '1';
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
  }

  function initPage() {
    initTheme();
    initConfirm();
    initCopy();
  }

  async function navigate(url, push) {
    try {
      var resp = await fetch(url, {
        credentials: 'same-origin',
        headers: { Accept: 'text/html' }
      });
      if (!resp.ok) throw new Error('HTTP ' + resp.status);
      var html = await resp.text();
      var doc = new DOMParser().parseFromString(html, 'text/html');
      var app = doc.querySelector('.app');
      if (!app) throw new Error('no app shell');
      document.querySelector('.app').replaceWith(app);
      document.title = doc.title;
      if (push) history.pushState({ url: url }, '', url);
      initPage();
      window.scrollTo(0, 0);
    } catch (e) {
      window.location.href = url;
    }
  }

  document.addEventListener('click', function (event) {
    if (event.defaultPrevented || event.button !== 0) return;
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
    var link = event.target.closest('a[data-nav]');
    if (!link || link.target) return;
    var href = link.getAttribute('href');
    if (!href || href.charAt(0) === '#') return;
    var url = new URL(href, window.location.href);
    if (url.origin !== window.location.origin) return;
    event.preventDefault();
    navigate(url.href, true);
  });

  window.addEventListener('popstate', function () {
    navigate(window.location.href, false);
  });

  initPage();
})();
