// PromptGate web UI — YAML editor.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// A plain textarea over a highlighted copy of its text: the textarea
// keeps native editing, undo and accessibility; the layer below only
// colours comments, keys, ${ENV} references, strings and numbers.
(function () {
  'use strict';
  function esc(s) {
    return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
  }
  function span(cls, s) { return '<span class="' + cls + '">' + esc(s) + '</span>'; }

  // commentAt finds a # comment outside quotes, after a space or at the start.
  function commentAt(l) {
    var q = '';
    for (var i = 0; i < l.length; i++) {
      var c = l[i];
      if (q) { if (c === q) q = ''; continue; }
      if (c === '"' || c === "'") q = c;
      else if (c === '#' && (i === 0 || l[i - 1] === ' ' || l[i - 1] === '\t')) return i;
    }
    return -1;
  }

  function value(v) {
    var m = /^(\s*)(.*?)(\s*)$/.exec(v);
    var body = m[2], out = esc(m[1]);
    if (/^(true|false|null|~|-?\d+(\.\d+)?)$/.test(body)) out += span('hl-n', body);
    else if (/^(".*"|'.*')$/.test(body)) out += span('hl-s', body);
    else out += esc(body).replace(/\$\{[A-Za-z_][A-Za-z0-9_]*\}/g, function (e) { return '<span class="hl-e">' + e + '</span>'; });
    return out + esc(m[3]);
  }

  function line(l) {
    var c = commentAt(l);
    var code = c < 0 ? l : l.slice(0, c), comment = c < 0 ? '' : span('hl-c', l.slice(c));
    var m = /^(\s*(?:-\s+)?)([^\s#'"][^:]*?|"[^"]*"|'[^']*')(:)(\s.*|$)/.exec(code);
    if (m) return esc(m[1]) + span('hl-k', m[2]) + esc(m[3]) + value(m[4]) + comment;
    var d = /^(\s*-\s+)(.*)$/.exec(code);
    if (d) return esc(d[1]) + value(d[2]) + comment;
    return value(code) + comment;
  }

  function setup(box) {
    var ta = box.querySelector('textarea'), hl = box.querySelector('.editor-hl'), gut = box.querySelector('.editor-gutter');
    function render() {
      var lines = ta.value.split('\n');
      hl.innerHTML = lines.map(line).join('\n') + '\n';
      var n = '';
      for (var i = 1; i <= lines.length; i++) n += i + '\n';
      gut.textContent = n;
      sync();
    }
    function sync() {
      hl.scrollTop = ta.scrollTop;
      hl.scrollLeft = ta.scrollLeft;
      gut.scrollTop = ta.scrollTop;
    }
    ta.addEventListener('input', render);
    ta.addEventListener('scroll', sync);
    ta.addEventListener('keydown', function (e) {
      if (e.key === 'Tab' && !e.shiftKey && !e.metaKey && !e.ctrlKey) {
        e.preventDefault(); // YAML indents with spaces
        var s = ta.selectionStart;
        ta.setRangeText('  ', s, ta.selectionEnd, 'end');
        render();
      } else if ((e.metaKey || e.ctrlKey) && e.key === 's') {
        e.preventDefault();
        var save = document.querySelector('[data-save]');
        if (save) save.click();
      }
    });
    render();
  }
  document.addEventListener('DOMContentLoaded', function () {
    document.querySelectorAll('[data-editor]').forEach(setup);
  });
})();
