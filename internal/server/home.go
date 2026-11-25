// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package server

import (
	"html/template"
	"net"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/version"
)

// home answers GET / on the gateway's port. A browser gets a short page
// saying PromptGate runs and where the web UI is; every other client gets
// the JSON 404 it always got, so API tooling sees no change.
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		notFound(w, r)
		return
	}
	cfg := s.Current().Config
	host := r.Host
	if host == "" {
		host = "127.0.0.1"
	}
	page := homePage{
		Logo: version.Logo, Version: version.Version, Tagline: version.Tagline,
		Base: "http://" + host, MCP: cfg.Surfaces.MCPGateway.Mount,
	}
	if cfg.UI.On() {
		page.UI = uiURL(cfg.UI.Mount, cfg.UI.Listen, host)
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_ = homeTmpl.Execute(w, page)
}

// uiURL is where a browser reaches the web UI: under the gateway's own
// host when it is mounted, else on its listener — with the host the
// browser used when the UI listens on every interface.
func uiURL(mount, listen, reqHost string) string {
	if mount != "" {
		return strings.TrimSuffix(mount, "/") + "/"
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = reqHost
		if h, _, err := net.SplitHostPort(reqHost); err == nil {
			host = h
		}
	}
	return "http://" + net.JoinHostPort(strings.Trim(host, "[]"), port) + "/"
}

type homePage struct {
	Logo, Version, Tagline string
	Base, UI, MCP          string
}

var homeTmpl = template.Must(template.New("home").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>PromptGate</title>
<style>
:root { --bg: #fafafa; --fg: #18181b; --dim: #71717a; --accent: #0891b2; --box: #f0f0f2; }
@media (prefers-color-scheme: dark) { :root { --bg: #111113; --fg: #e4e4e7; --dim: #8b8b94; --accent: #22d3ee; --box: #1c1c20; } }
body { margin: 0; background: var(--bg); color: var(--fg); font: 15px/1.6 system-ui, sans-serif; }
main { max-width: 640px; margin: 0 auto; padding: 48px 16px; }
pre { color: var(--accent); font-size: 12px; line-height: 1.2; overflow-x: auto; margin: 0 0 8px; }
.dim { color: var(--dim); }
a.button { display: inline-block; margin: 24px 0; padding: 10px 18px; border-radius: 8px; background: var(--accent); color: var(--bg); text-decoration: none; font-weight: 600; }
dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 16px; margin: 24px 0; }
dt { color: var(--dim); }
dd { margin: 0; }
code { font: 13px ui-monospace, monospace; background: var(--box); padding: 2px 6px; border-radius: 4px; overflow-wrap: anywhere; }
footer { margin-top: 40px; font-size: 13px; }
footer a { color: var(--dim); }
</style></head>
<body><main>
<pre aria-label="PromptGate">{{.Logo}}</pre>
<div><strong>{{.Version}}</strong> <span class="dim">· {{.Tagline}}</span></div>
<p>PromptGate is running. This port is where apps and agents send their requests.</p>
{{if .UI}}<a class="button" href="{{.UI}}">Open the web UI</a>{{else}}<p class="dim">The web UI is turned off (<code>ui.enabled</code>).</p>{{end}}
<dl>
<dt>OpenAI SDKs</dt><dd><code>OPENAI_BASE_URL={{.Base}}/v1</code></dd>
<dt>Anthropic SDKs</dt><dd><code>ANTHROPIC_BASE_URL={{.Base}}</code></dd>
<dt>MCP agents</dt><dd><code>{{.Base}}{{.MCP}}</code></dd>
</dl>
<footer class="dim"><a href="https://docs.promptgate.dev">Documentation</a> · by Akyros Labs</footer>
</main></body></html>
`))
