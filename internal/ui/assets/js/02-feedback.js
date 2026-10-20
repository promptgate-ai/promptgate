// PromptGate web UI — toasts and confirmation dialogs.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
(function () {
  'use strict';
  var pg = (window.pg = window.pg || {});

  function dismiss(el) {
    el.classList.remove('show');
    setTimeout(function () { el.remove(); }, 200);
  }

  // pg.toast shows a message for a few seconds; kind is 'success'
  // (default) or 'error'.
  pg.toast = function (message, kind) {
    var stack = document.getElementById('toasts');
    if (!stack) return;
    var el = document.createElement('div');
    el.className = 'toast' + (kind === 'error' ? ' error' : '');
    el.setAttribute('role', kind === 'error' ? 'alert' : 'status');
    var dot = document.createElement('span');
    dot.className = 'dot';
    var text = document.createElement('span');
    text.textContent = String(message == null ? '' : message);
    el.appendChild(dot);
    el.appendChild(text);
    el.addEventListener('click', function () { dismiss(el); });
    stack.appendChild(el);
    requestAnimationFrame(function () { el.classList.add('show'); });
    setTimeout(function () { dismiss(el); }, kind === 'error' ? 6000 : 2800);
  };

  // Messages the server flashed into the page.
  document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-flash]').forEach(function (f) {
      pg.toast(f.textContent, f.getAttribute('data-flash'));
      f.remove();
    });
  });

  // A form with data-confirm="question" asks first, in the shared
  // #confirm dialog; data-confirm-tone="err" marks it destructive.
  var pending = null;
  document.addEventListener('submit', function (e) {
    var form = e.target;
    if (!form.hasAttribute('data-confirm') || form === pending) return;
    var dlg = document.getElementById('confirm');
    if (!dlg || !dlg.showModal) return; // no dialog support: submit as is
    e.preventDefault();
    var tone = form.getAttribute('data-confirm-tone') === 'err' ? 'err' : 'warn';
    dlg.querySelector('[data-confirm-title]').textContent = form.getAttribute('data-confirm');
    dlg.querySelector('[data-confirm-body]').textContent = form.getAttribute('data-confirm-body') || '';
    dlg.querySelector('[data-confirm-ok]').textContent = form.getAttribute('data-confirm-ok') || 'Confirm';
    dlg.querySelector('[data-confirm-ok]').className = 'btn ' + (tone === 'err' ? 'danger' : 'warn');
    dlg.querySelector('.dialog-icon').className = 'dialog-icon ' + tone;
    dlg.returnValue = '';
    dlg.onclose = function () {
      if (dlg.returnValue === 'ok') {
        pending = form;
        if (form.requestSubmit) form.requestSubmit(); else form.submit();
        pending = null;
      }
    };
    dlg.showModal();
  });

  // A click on the backdrop closes a dialog.
  document.addEventListener('click', function (e) {
    if (e.target.tagName === 'DIALOG') e.target.close();
    var c = e.target.closest('[data-dialog-close]');
    if (c) c.closest('dialog').close(c.value || '');
  });
})();
