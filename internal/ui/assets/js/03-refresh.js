// PromptGate web UI — live pages.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// An element with data-refresh="<seconds>" is reloaded in place while
// the tab is visible: the page is fetched again and the element swapped,
// so charts and numbers stay current without a full reload.
(function () {
  'use strict';
  function start(el) {
    var every = parseInt(el.getAttribute('data-refresh'), 10) * 1000;
    if (!(every >= 5000)) return;
    var busy = false;
    setInterval(function () {
      if (document.hidden || busy) return;
      busy = true;
      fetch(location.href, { credentials: 'same-origin', headers: { 'X-Requested-With': 'refresh' } })
        .then(function (r) {
          if (r.redirected || !r.ok) throw new Error('refresh ' + r.status);
          return r.text();
        })
        .then(function (html) {
          var doc = new DOMParser().parseFromString(html, 'text/html');
          var next = doc.querySelector('[data-refresh]');
          if (next) el.replaceChildren.apply(el, Array.prototype.slice.call(next.childNodes));
        })
        .catch(function () { /* signed out or offline: the next click shows it */ })
        .then(function () { busy = false; });
    }, every);
  }
  document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-refresh]').forEach(start);
  });
})();
