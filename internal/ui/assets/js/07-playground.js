// PromptGate web UI — playground.
// Copyright © 2026 Akyros Labs LLC. SPDX-License-Identifier: BUSL-1.1
//
// Posts the active tab's fields as JSON and reads the answer as it
// streams back (server-sent events over fetch: "delta", then "done").
(function () {
  'use strict';
  function csrf() {
    var m = document.querySelector('meta[name="csrf-token"]');
    return m ? m.getAttribute('content') : '';
  }
  function activeMode(form) {
    var tab = form.querySelector('[data-tabs="mode"] .tab.active');
    return tab ? tab.getAttribute('data-tab') : 'model';
  }
  function collect(form) {
    var mode = activeMode(form), panel = form.querySelector('[data-panel="mode:' + mode + '"]');
    var req = { mode: mode, variables: {}, stream: form.elements.stream.checked,
      user: form.elements.user.value, provider_key: form.elements.provider_key ? form.elements.provider_key.value : '' };
    if (mode === 'endpoint' && form.elements.endpoint) {
      req.endpoint = form.elements.endpoint.value;
      panel = panel.querySelector('[data-ep-inputs="' + req.endpoint + '"]') || panel;
    }
    panel.querySelectorAll('input, textarea, select').forEach(function (el) {
      if (!el.name) return;
      if (el.name.indexOf('var:') === 0) req.variables[el.name.slice(4)] = el.value;
      else if (el.name !== 'endpoint') req[el.name] = el.value;
    });
    return req;
  }
  function fact(dl, k, v) {
    if (v === '' || v === undefined || v === null || v === false) return;
    var dt = document.createElement('dt'), dd = document.createElement('dd');
    dt.textContent = k; dd.textContent = String(v); dd.className = 'mono';
    dl.appendChild(dt); dl.appendChild(dd);
  }

  function run(form) {
    var box = document.querySelector('[data-result]'), answer = box.querySelector('[data-answer]'),
      err = box.querySelector('[data-error]'), status = box.querySelector('[data-status]'), facts = box.querySelector('[data-facts]');
    var runBtn = form.querySelector('[data-run]'), stop = form.querySelector('[data-stop]');
    box.hidden = false; answer.textContent = ''; err.hidden = true; facts.textContent = '';
    status.className = 'chip'; status.textContent = 'running…';
    var ctl = new AbortController();
    runBtn.disabled = true; stop.hidden = false;
    stop.onclick = function () { ctl.abort(); };
    function finish() { runBtn.disabled = false; stop.hidden = true; }
    fetch(form.getAttribute('data-playground'), {
      method: 'POST', credentials: 'same-origin', signal: ctl.signal,
      headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf() },
      body: JSON.stringify(collect(form))
    }).then(function (res) {
      if (!res.ok) return res.text().then(function (t) { throw new Error(t || res.statusText); });
      var reader = res.body.getReader(), dec = new TextDecoder(), buf = '';
      function pump() {
        return reader.read().then(function (r) {
          if (r.done) return;
          buf += dec.decode(r.value, { stream: true });
          var i;
          while ((i = buf.indexOf('\n\n')) >= 0) {
            var ev = buf.slice(0, i), name = '', data = '';
            buf = buf.slice(i + 2);
            ev.split('\n').forEach(function (l) {
              if (l.indexOf('event: ') === 0) name = l.slice(7);
              else if (l.indexOf('data: ') === 0) data += l.slice(6);
            });
            var v = JSON.parse(data);
            if (name === 'delta') answer.textContent += v;
            if (name === 'done') {
              status.textContent = v.status;
              status.className = 'chip ' + (v.status < 300 ? 'ok' : v.status < 500 ? 'warn' : 'err');
              if (v.error) { err.hidden = false; err.textContent = v.error; }
              fact(facts, 'Latency', v.latency_ms + ' ms'); fact(facts, 'First byte', v.ttfb_ms ? v.ttfb_ms + ' ms' : '');
              fact(facts, 'Tokens in → out', v.input_tokens + ' → ' + v.output_tokens); fact(facts, 'Cost', v.cost);
              fact(facts, 'Model', v.model); fact(facts, 'Route', v.route); fact(facts, 'Answer cache', v.cache ? 'hit' : '');
              fact(facts, 'Fallback', v.fallback); fact(facts, 'Guardrails', v.guard); fact(facts, 'Key', v.key);
            }
          }
          return pump();
        });
      }
      return pump();
    }).catch(function (e) {
      if (e.name === 'AbortError') { status.textContent = 'stopped'; return; }
      err.hidden = false; err.textContent = e.message; status.textContent = 'failed'; status.className = 'chip err';
    }).then(finish);
  }

  document.addEventListener('submit', function (e) {
    var form = e.target.closest('[data-playground]');
    if (!form) return;
    e.preventDefault();
    run(form);
  });
  document.addEventListener('change', function (e) {
    if (!e.target.matches('[data-ep-select]')) return;
    document.querySelectorAll('[data-ep-inputs]').forEach(function (g) {
      g.hidden = g.getAttribute('data-ep-inputs') !== e.target.value;
    });
  });
})();
