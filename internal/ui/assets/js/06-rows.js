// PromptGate web UI — editable table rows.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// A button with data-add-row="<template id>" appends a copy of that
// <template> to the tbody marked data-rows="<same id>"; data-remove-row
// removes its row.
(function () {
  'use strict';
  document.addEventListener('click', function (e) {
    var add = e.target.closest('[data-add-row]');
    if (add) {
      var id = add.getAttribute('data-add-row');
      var tpl = document.getElementById(id);
      var body = document.querySelector('[data-rows="' + id + '"]');
      if (!tpl || !body) return;
      body.appendChild(tpl.content.cloneNode(true));
      var first = body.lastElementChild && body.lastElementChild.querySelector('input');
      if (first) first.focus();
      return;
    }
    var rm = e.target.closest('[data-remove-row]');
    if (rm) {
      var tr = rm.closest('tr');
      if (tr) tr.remove();
    }
  });
})();
