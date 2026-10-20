// PromptGate web UI — applies the theme before the first paint.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
(function () {
  var t = null;
  try { t = localStorage.getItem('pg_theme'); } catch (e) {}
  if (t !== 'dark' && t !== 'light') {
    t = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  document.documentElement.setAttribute('data-theme', t);
})();
