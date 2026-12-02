// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

var secretRe = regexp.MustCompile(`pg_[A-Za-z0-9_-]{20,}`)

func TestKeysLifecycle(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, endpointsConfig)
	keysPath := filepath.Join(filepath.Dir(path), "keys.yaml")
	c := h.signIn("admin", testPassword)
	csrf := h.csrf(c)
	if _, body := h.do("GET", "/keys", c, nil); !strings.Contains(body, "No keys yet") {
		t.Error("empty list")
	}
	if _, body := h.do("GET", "/keys/new", c, nil); !strings.Contains(body, `name="provider" value="openai"`) || !strings.Contains(body, `value="ticket"`) {
		t.Error("the form offers providers and endpoints")
	}
	res, body := h.do("POST", "/keys/new", c, url.Values{"csrf": {csrf}, "name": {"support-app"}, "provider": {"openai"},
		"endpoint": {"ticket"}, "users": {"required"}})
	secret := secretRe.FindString(body)
	if res.StatusCode != 200 || secret == "" || res.Header.Get("Cache-Control") != "no-store" || !strings.Contains(body, "Copy it now") {
		t.Fatalf("create: %d %q", res.StatusCode, secret)
	}
	raw, _ := os.ReadFile(keysPath)
	if strings.Contains(string(raw), secret) || !strings.Contains(string(raw), auth.Hash(secret)) {
		t.Fatalf("only the hash may be stored:\n%s", raw)
	}
	keys, _ := config.ParseKeysFile(raw)
	if len(keys) != 1 || keys[0].Users != config.UsersRequired || keys[0].Endpoints[0] != "ticket" || keys[0].Providers[0] != "openai" {
		t.Errorf("stored key %+v", keys)
	}
	if k, ok := h.snap.Keys.Lookup(secret); !ok || k.Name != "support-app" {
		t.Error("the gateway accepts the new key at once")
	}
	log := h.audited(5)
	for _, e := range log {
		if strings.Contains(e.Detail, secret) {
			t.Error("the secret must not reach the audit trail")
		}
	}
	for name, want := range map[string]string{"support-app": "exists already", "bad name": "Names use letters"} {
		if res, body := h.do("POST", "/keys/new", c, url.Values{"csrf": {csrf}, "name": {name}}); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%q: %d", name, res.StatusCode)
		}
	}

	// Change what it may do: the secret stays.
	res, _ = h.do("POST", "/keys/support-app", c, url.Values{"csrf": {csrf}, "users": {"optional"}})
	if res.Header.Get("Location") != "/keys/support-app?done=key" {
		t.Fatalf("update: %d %v", res.StatusCode, res.Header)
	}
	keys, _ = config.ParseKeysFile(must(os.ReadFile(keysPath)))
	if keys[0].Hash != auth.Hash(secret) || keys[0].Users != "" || len(keys[0].Providers) != 0 {
		t.Errorf("updated %+v", keys[0])
	}
	h.do("POST", "/keys/support-app/disable", c, url.Values{"csrf": {csrf}})
	if _, ok := h.snap.Keys.Lookup(secret); ok {
		t.Error("a disabled key is refused")
	}
	if _, body := h.do("GET", "/keys", c, nil); !strings.Contains(body, "disabled") {
		t.Error("list shows it disabled")
	}
	h.do("POST", "/keys/support-app/enable", c, url.Values{"csrf": {csrf}})
	res, body = h.do("POST", "/keys/support-app/rotate", c, url.Values{"csrf": {csrf}})
	rotated := secretRe.FindString(body)
	if res.StatusCode != 200 || rotated == "" || rotated == secret || !strings.Contains(body, "previous one no longer works") {
		t.Fatalf("rotate: %d", res.StatusCode)
	}
	if _, ok := h.snap.Keys.Lookup(secret); ok {
		t.Error("the old secret stops working")
	}
	if _, ok := h.snap.Keys.Lookup(rotated); !ok {
		t.Error("the new secret works")
	}
	res, _ = h.do("POST", "/keys/support-app/delete", c, url.Values{"csrf": {csrf}})
	if res.Header.Get("Location") != "/keys?done=key_deleted" || h.snap.Keys.Len() != 0 {
		t.Errorf("delete: %v %d", res.Header, h.snap.Keys.Len())
	}
	for _, p := range []string{"/keys/nope/disable", "/keys/support-app/explode"} {
		if res, _ := h.do("POST", p, c, url.Values{"csrf": {csrf}}); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}

func TestInlineKeysAreReadOnly(t *testing.T) {
	h := newHarness(t, "")
	_, hash, _ := auth.Generate()
	liveConfig(t, h, "keys:\n  - name: ops\n    hash: "+hash+"\n")
	h.logRequests(request(h.now, "m", "ops", 200, "10"))
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/keys", c, nil)
	if !strings.Contains(body, "config file") || !strings.Contains(body, ">today<") {
		t.Error("list: inline marker and last use")
	}
	_, body = h.do("GET", "/keys/ops", c, nil)
	if !strings.Contains(body, "defined under <code>keys:</code> in the config file") || strings.Contains(body, "Rotate secret") {
		t.Error("an inline key is read-only")
	}
	if res, body := h.do("POST", "/keys/ops", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 422 || !strings.Contains(body, "change it there") {
		t.Errorf("edit inline: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/keys/ops/delete", c, url.Values{"csrf": {h.csrf(c)}}); res.StatusCode != 404 {
		t.Errorf("delete inline: %d", res.StatusCode)
	}
	if res, _ := h.do("GET", "/keys/nope", c, nil); res.StatusCode != 404 {
		t.Errorf("unknown key: %d", res.StatusCode)
	}
}

// The key form edits MCP access and the control level, and shows them.
func TestKeyFormMCP(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, endpointsConfig+"mcp:\n  servers:\n    docs: { url: \"https://docs.example/mcp\" }\n")
	keysPath := filepath.Join(filepath.Dir(path), "keys.yaml")
	raw, _ := config.KeysFileBytes([]config.Key{{Name: "agent", Hash: auth.Hash("pg_x"), MCP: []string{"docs", "endpoint/ticket"}, Control: config.ControlRead}})
	if err := os.WriteFile(keysPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.u.opts.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	c := h.signIn("admin", testPassword)
	_, page := h.do("GET", "/keys/agent", c, nil)
	for _, want := range []string{`name="mcp" value="docs" checked`, `name="mcp" value="endpoint">`, `value="endpoint/ticket"`, `<option selected>read</option>`} {
		if !strings.Contains(page, want) {
			t.Errorf("form lacks %s", want)
		}
	}
	res, body := h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "users": {"required"}, "mcp": {"docs"},
		"mcp_tools": {"endpoint/ticket, docs/search"}, "control": {"write"}})
	if res.Header.Get("Location") != "/keys/agent?done=key" {
		t.Fatalf("update: %d %s", res.StatusCode, body)
	}
	keys, _ := config.ParseKeysFile(must(os.ReadFile(keysPath)))
	if len(keys) != 1 || strings.Join(keys[0].MCP, ",") != "docs,endpoint/ticket,docs/search" || keys[0].Control != config.ControlWrite ||
		keys[0].Users != config.UsersRequired || keys[0].Hash != auth.Hash("pg_x") {
		t.Errorf("after edit: %+v", keys)
	}
	h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "control": {"none"}})
	if keys, _ := config.ParseKeysFile(must(os.ReadFile(keysPath))); len(keys[0].MCP) != 0 || keys[0].Control != "" {
		t.Errorf("unchecked: every server, no control: %+v", keys)
	}
	if res, _ := h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "mcp_tools": {"ghost/x"}}); res.StatusCode != 422 {
		t.Errorf("an unknown server is refused: %d", res.StatusCode)
	}
	// Access levels: the "*" level and exceptions, back in the form.
	h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "access": {"read"}, "access_more": {"mcp:docs=write, mcp:docs/search=full"}, "approve": {"write"}})
	keys, _ = config.ParseKeysFile(must(os.ReadFile(keysPath)))
	if a := keys[0].Access; keys[0].Approve != config.ClassWrite || len(a) != 3 || a["*"] != config.AccessRead || a["mcp:docs"] != config.AccessWrite || a["mcp:docs/search"] != config.AccessFull {
		t.Errorf("access: %+v", a)
	}
	if _, page := h.do("GET", "/keys/agent", c, nil); !strings.Contains(page, `value="mcp:docs=write, mcp:docs/search=full"`) ||
		!strings.Contains(page, `<option selected>read</option>`) {
		t.Error("the form shows the access levels")
	}
	for more, want := range map[string]string{"docs=write": "is not *, mcp:", "mcp:docs": "write ref=level", "mcp:docs=admin": "level must be", "mcp:ghost=read": "unknown MCP server"} {
		if res, body := h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "access_more": {more}}); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", more, res.StatusCode)
		}
	}
	h.do("POST", "/keys/agent", c, url.Values{"csrf": {h.csrf(c)}, "access": {"full"}})
	if keys, _ := config.ParseKeysFile(must(os.ReadFile(keysPath))); keys[0].Access != nil || keys[0].Approve != "" {
		t.Errorf("full without exceptions stays out of the file: %+v", keys[0].Access)
	}
}
