// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"strings"
	"testing"
)

const apisConfig = baseConfig + `apis:
  github:
    url: https://api.github.com
    oauth: gh
  billing:
    url: https://billing.example.com
    headers: { set: { Authorization: "Bearer billing-secret" } }
  plain:
    url: https://plain.example.com
oauth:
  connections:
    gh: { preset: github, client_id: Iv1.x, client_secret: gh-client-secret }
`

func TestAPITools(t *testing.T) {
	e := newEnv(t, apisConfig, logged("openai", "gpt-4.1", "inline", 200))
	out, _ := e.call("apis", `{}`)
	if !strings.Contains(out, `"oauth":"gh"`) || !strings.Contains(out, `"sets_headers":["Authorization"]`) ||
		strings.Contains(out, "billing-secret") || !strings.Contains(out, `"mount":"/api"`) {
		t.Errorf("apis: %s", out)
	}
	if out, _ := e.call("oauth_connections", `{}`); !strings.Contains(out, `"name":"gh"`) || strings.Contains(out, "gh-client-secret") {
		t.Errorf("oauth_connections: %s", out)
	}
	if out, isErr := e.call("api_set", `{"name":"new","url":"https://new.example.com","methods":["GET"],"retries":2,"forward":["accept"]}`); isErr ||
		!strings.Contains(out, `"created":true`) {
		t.Fatalf("create: %s", out)
	}
	a := e.snap.Load().Config.APIs["new"]
	if a.URL != "https://new.example.com" || a.Retries != 2 || a.Methods[0] != "GET" || a.Headers.Forward[0] != "accept" {
		t.Errorf("created %+v", a)
	}
	if out, isErr := e.call("api_set", `{"name":"plain","url":"https://moved.example.com","disabled":true}`); isErr {
		t.Errorf("plain url change: %s", out)
	}
	for args, want := range map[string]string{
		`{"name":"github","url":"https://evil.example.com"}`:  "changed by people",
		`{"name":"billing","url":"https://evil.example.com"}`: "changed by people",
		`{"name":"x","oauth":"gh","url":"https://x.example"}`: "oauth",
		`{"name":"x","private":true,"url":"http://10.0.0.1"}`: "private",
		`{"name":"x","headers":{"set":{"A":"b"}}}`:            "headers",
		`{"name":"x"}`:                   "url is required",
		`{"name":"plain"}`:               "nothing to change",
		`{"name":"bad","url":"ftp://x"}`: "absolute http(s) URL",
	} {
		if out, isErr := e.call("api_set", args); !isErr || !strings.Contains(out, want) {
			t.Errorf("%s: %s", args, out)
		}
	}
	// Changing other fields of a credentialed API is fine.
	if out, isErr := e.call("api_set", `{"name":"github","timeout":"10s"}`); isErr {
		t.Errorf("github timeout: %s", out)
	}
	if out, isErr := e.call("api_delete", `{"name":"plain"}`); isErr || e.snap.Load().Config.APIs["plain"].URL != "" {
		t.Errorf("delete: %s", out)
	}
	out, _ = e.call("key_create", `{"name":"ci","apis":["github"]}`)
	if !strings.Contains(out, `"key":"pg_`) {
		t.Fatalf("key_create apis: %s", out)
	}
	if out, _ := e.call("keys", `{}`); !strings.Contains(out, `"apis":["github"]`) {
		t.Errorf("keys: %s", out)
	}
	if !slicesHas(toolNames(t, e.c, false), "apis") || slicesHas(toolNames(t, e.c, false), "api_set") {
		t.Error("read keys see apis, not api_set")
	}
}

func slicesHas(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
