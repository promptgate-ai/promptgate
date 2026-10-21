// PromptGate web UI — live request log.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// A button with data-live="<stream url>" toggles a server-sent event
// stream; each event is a rendered table row, put on top of the table.
(function () {
  'use strict';
  var maxRows = 500;

  function toggle(btn) {
    var body = document.querySelector('[data-log-rows]');
    if (!body) return;
    if (btn._es) {
      btn._es.close();
      btn._es = null;
      set(btn, false);
      return;
    }
    var es = new EventSource(btn.getAttribute('data-live'));
    btn._es = es;
    set(btn, true);
    es.addEventListener('row', function (e) {
      var old = body.querySelector('tr[data-id="' + e.lastEventId + '"]');
      if (old) return; // already shown
      body.insertAdjacentHTML('afterbegin', e.data);
      var tr = body.firstElementChild;
      if (tr) tr.classList.add('fresh');
      while (body.children.length > maxRows) body.removeChild(body.lastElementChild);
      var empty = document.querySelector('.card .empty');
      if (empty) empty.remove();
    });
    es.addEventListener('end', function () { es.close(); btn._es = null; set(btn, false); });
    es.addEventListener('skip', function () {
      if (!btn._skipNoted && window.pg && pg.toast) pg.toast('Busy: the live view shows the newest requests and skips the rest.');
      btn._skipNoted = true;
    });
  }

  function set(btn, on) {
    btn.setAttribute('aria-pressed', on ? 'true' : 'false');
    var dot = btn.querySelector('.pulse');
    if (dot) dot.classList.toggle('idle', !on);
  }

  document.addEventListener('click', function (e) {
    var btn = e.target.closest('[data-live]');
    if (btn) toggle(btn);
  });
  // Live by default when the page is opened with #live.
  document.addEventListener('DOMContentLoaded', function () {
    var btn = document.querySelector('[data-live]');
    if (btn && location.hash === '#live') toggle(btn);
  });
})();
