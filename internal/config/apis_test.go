// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
	"time"
)

func TestAPILoad(t *testing.T) {
	d := Default()
	if d.Surfaces.APIGateway.Mount != "/api" || d.APIsOn() {
		t.Errorf("defaults = %+v", d.Surfaces)
	}
	body := `apis:
  github:
    url: https://api.github.com
    methods: [get, POST]
    headers:
      forward: [accept, content-type]
      block: [x-debug]
      set: { Authorization: "Bearer ${GH}", X-Caller: "{{ key }}/{{user}}" }
  internal:
    url: http://10.0.0.5:8080/v2/
    private: true
    query: drop
    retries: 2
    timeout: 5s
security:
  ssrf:
    allow: [10.0.5.0/24, intranet.example.com, "::1"]
limits:
  apis: { github: 300/m, "*": 60/m }
keys:
  - name: ci
    hash: sha256:` + strings.Repeat("a", 64) + `
    apis: [github]
`
	cfg, _, err := Load(Options{Path: write(t, body), Getenv: env(map[string]string{"GH": "ghp_x"})})
	if err != nil {
		t.Fatal(err)
	}
	gh, in := cfg.APIs["github"], cfg.APIs["internal"]
	if gh.Methods[0] != "GET" || gh.Headers.Set["Authorization"] != "Bearer ghp_x" || gh.Timeout != DefaultAPITimeout ||
		gh.MaxRequestBytes != DefaultAPIRequestBytes || gh.MaxResponseBytes != DefaultAPIResponseBytes || gh.Query != APIQueryKeep {
		t.Errorf("github = %+v", gh)
	}
	if !in.Private || in.Query != APIQueryDrop || in.Retries != 2 || in.Timeout.Std() != 5*time.Second {
		t.Errorf("internal = %+v", in)
	}
	if cfg.Keys[0].APIs[0] != "github" || len(cfg.Security.SSRF.Allow) != 3 || !cfg.APIsOn() {
		t.Errorf("keys/security = %+v %+v", cfg.Keys[0], cfg.Security)
	}
	if g := cfg.Security.SSRF.Guard(false); g == nil || !g.AllowsHost("intranet.example.com") {
		t.Error("guard from config")
	}
	if cfg.Security.SSRF.Guard(true) != nil {
		t.Error("a private API has no guard")
	}
	vars := map[string]string{"key": "ci", "user": "u1"}
	if got := APIHeaderValue(gh.Headers.Set["X-Caller"], func(n string) string { return vars[n] }); got != "ci/u1" {
		t.Errorf("header value = %q", got)
	}
}

func TestAPIInvalid(t *testing.T) {
	key := "keys:\n  - name: k\n    hash: sha256:" + strings.Repeat("a", 64) + "\n"
	api := func(fields string) string { return "apis:\n  x: { url: https://a.example, " + fields + " }\n" }
	bad := map[string]string{
		"must be an absolute http(s) URL":         "apis:\n  x: { url: ftp://a/ }\n",
		"credentials in the URL":                  "apis:\n  x: { url: \"https://u:p@a.example\" }\n",
		"no query or fragment":                    "apis:\n  x: { url: \"https://a.example/?a=1\" }\n",
		`methods: "TRACE" is not one of`:          api("methods: [TRACE]"),
		"Authorization is never forwarded":        api("headers: { forward: [Authorization] }"),
		"headers: \"a b\" is not a header name":   api("headers: { block: [\"a b\"] }"),
		"Host is set by the gateway itself":       api("headers: { set: { Host: x } }"),
		"contains control characters":             api("headers: { set: { X-A: \"a\\r\\nX-B: b\" } }"),
		"{{ secret }} is not one of":              api("headers: { set: { X-A: \"{{ secret }}\" } }"),
		"unbalanced {{ }}":                        api("headers: { set: { X-A: \"{{ key\" } }"),
		`query: "strip" is not one of keep, drop`: api("query: strip"),
		"retries: must be 0–5":                    api("retries: 9"),
		"must not be negative":                    api("timeout: -1s"),
		"name must be lowercase letters":          "apis:\n  GitHub: { url: https://a.example }\n",
		`apis: unknown API "nope"`:                key + "    apis: [nope]\n",
		`security.ssrf.allow: "bad host!"`:        "security:\n  ssrf: { allow: [\"bad host!\"] }\n",
		"overlaps surfaces.ai_gateway.mount":      "surfaces:\n  api_gateway: { mount: /gw/api }\n",
		`limits.apis.ghost: unknown API "ghost"`:  "limits:\n  apis: { ghost: 1/s }\n",
		`guardrails.apis.ghost: unknown API`:      "guardrails:\n  apis:\n    ghost: { secrets: {} }\n",
		"overlaps surfaces.mcp_gateway.mount":     "surfaces:\n  api_gateway: { mount: /mcp }\n",
		"overlaps surfaces.api_gateway.mount":     "ui:\n  mount: /api/ui\n",
		"surfaces.api_gateway.mount: \"/v1/api\"": "surfaces:\n  api_gateway: { mount: /v1/api }\n",
	}
	for want, body := range bad {
		_, _, err := Load(Options{Path: write(t, body)})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: got %v, want %q", body, err, want)
		}
	}
}
