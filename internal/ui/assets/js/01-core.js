// PromptGate web UI — theme, navigation, menus, tabs, copy buttons.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// The page's Content-Security-Policy forbids inline scripts and event
// attributes, so every behaviour is wired here by data-* attributes.
(function () {
  'use strict';
  var pg = (window.pg = window.pg || {});
  var root = document.documentElement;

  function stored() {
    try { return localStorage.getItem('pg_theme'); } catch (e) { return null; }
  }

  // Follow the system theme until the user picks one.
  if (window.matchMedia) {
    var mq = window.matchMedia('(prefers-color-scheme: dark)');
    var follow = function (e) {
      if (!stored()) root.setAttribute('data-theme', e.matches ? 'dark' : 'light');
    };
    if (mq.addEventListener) mq.addEventListener('change', follow);
  }

  pg.toggleTheme = function () {
    var next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
    root.setAttribute('data-theme', next);
    try { localStorage.setItem('pg_theme', next); } catch (e) {}
  };

  function closeMenus(except) {
    document.querySelectorAll('.menu.open').forEach(function (m) {
      if (m !== except) {
        m.classList.remove('open');
        var b = m.querySelector('[data-menu-toggle]');
        if (b) b.setAttribute('aria-expanded', 'false');
      }
    });
  }

  pg.switchTab = function (group, key) {
    document.querySelectorAll('[data-tabs="' + group + '"] [data-tab]').forEach(function (t) {
      var on = t.getAttribute('data-tab') === key;
      t.classList.toggle('active', on);
      t.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    document.querySelectorAll('[data-panel^="' + group + ':"]').forEach(function (p) {
      p.hidden = p.getAttribute('data-panel') !== group + ':' + key;
    });
  };

  pg.copy = function (text, done) {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done, function () {});
      return;
    }
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); done(); } catch (e) {}
    document.body.removeChild(ta);
  };

  document.addEventListener('click', function (e) {
    var t = e.target.closest('[data-theme-toggle]');
    if (t) { pg.toggleTheme(); return; }

    t = e.target.closest('[data-nav-toggle]');
    if (t) { document.body.classList.toggle('nav-open'); return; }

    t = e.target.closest('[data-menu-toggle]');
    if (t) {
      var menu = t.closest('.menu');
      closeMenus(menu);
      var open = menu.classList.toggle('open');
      t.setAttribute('aria-expanded', open ? 'true' : 'false');
      return;
    }
    if (!e.target.closest('.menu-panel')) closeMenus(null);

    t = e.target.closest('[data-tab]');
    if (t && t.tagName === 'BUTTON') {
      var bar = t.closest('[data-tabs]');
      if (bar) pg.switchTab(bar.getAttribute('data-tabs'), t.getAttribute('data-tab'));
      return;
    }

    t = e.target.closest('[data-copy]');
    if (t) {
      var src = t.closest('.code-block');
      var pre = src && src.querySelector('pre');
      var text = t.getAttribute('data-copy') || (pre ? pre.innerText : '');
      var label = t.querySelector('span');
      pg.copy(text, function () {
        if (!label) return;
        var orig = label.textContent;
        label.textContent = t.getAttribute('data-copied') || 'Copied';
        setTimeout(function () { label.textContent = orig; }, 1200);
      });
    }
  });

  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') {
      closeMenus(null);
      document.body.classList.remove('nav-open');
    }
  });
})();
