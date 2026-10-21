// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
)

const endpointsConfig = `# my gateway
endpoints:
  ticket:
    model: openai:gpt-4.1-mini   # cheap
    system: You summarise tickets for {{ product }}.
    template: "Ticket: {{ body }}"
    variables:
      product: {type: string, default: PromptGate}
      body: {type: text, max_length: 200}
`

// liveConfig gives the harness a real config file: checks load it like
// the gateway, and a reload builds the snapshot from disk.
func liveConfig(t *testing.T, h *harness, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "promptgate.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	load := func(files config.Overlay) (*snapshot.Snapshot, error) {
		cfg, _, err := config.Load(config.Options{Path: path, Explicit: true, Files: files, Getenv: func(string) string { return "" }})
		if err != nil {
			return nil, err
		}
		return snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	}
	h.u.opts.ConfigPath = path
	h.u.opts.CheckConfig = func(files config.Overlay) error { _, err := load(files); return err }
	h.u.opts.Reload = func(context.Context) error {
		snap, err := load(nil)
		if err == nil {
			h.snap = snap
		}
		return err
	}
	if err := h.u.opts.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEndpointsListAndDetail(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/endpoints", c, nil)
	if !strings.Contains(body, "No endpoints yet") {
		t.Error("empty list")
	}
	liveConfig(t, h, endpointsConfig)
	e := request(h.now, "gpt-4.1-mini", "", 200, "10")
	e.Ext().Endpoint = "ticket"
	h.logRequests(e)
	_, body = h.do("GET", "/endpoints", c, nil)
	for _, want := range []string{`href="/endpoints/ticket"`, "openai:gpt-4.1-mini", "variables", `<td class="num mono">1</td>`} {
		if !strings.Contains(body, want) {
			t.Errorf("list misses %q", want)
		}
	}
	res, body := h.do("GET", "/endpoints/ticket", c, nil)
	for _, want := range []string{"product", "PromptGate", "at most 200 characters", "curl http://127.0.0.1:7878/gw/ticket",
		`model=&#34;endpoint:ticket&#34;`, "# cheap"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail misses %q", want)
		}
	}
	if m := cspViolation.FindString(body); res.StatusCode != 200 || m != "" {
		t.Errorf("%d %q", res.StatusCode, m)
	}
	_, body = h.do("GET", "/endpoints/ticket?preview=1&v.body=Printer+on+fire", c, nil)
	if !strings.Contains(body, "You summarise tickets for PromptGate.") || !strings.Contains(body, "Ticket: Printer on fire") {
		t.Error("preview must render the prompt")
	}
	_, body = h.do("GET", "/endpoints/ticket?preview=1&v.body="+strings.Repeat("x", 201), c, nil)
	if !strings.Contains(body, "The endpoint would refuse this") {
		t.Error("preview must show input problems")
	}
	for _, p := range []string{"/endpoints/nope", "/endpoints/Bad%20Name", "/endpoints/nope/edit"} {
		if res, _ := h.do("GET", p, c, nil); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
}

func TestCreateEndpoint(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, endpointsConfig)
	c := h.signIn("admin", testPassword)
	csrf := h.csrf(c)
	form := url.Values{"csrf": {csrf}, "name": {"faq"}, "model": {"openai:gpt-4.1-mini"}, "template": {"Answer: {{ question }}"},
		"var_name": {"question", ""}, "var_type": {"text", "string"}, "var_required": {"", ""}, "var_max_length": {"500", ""},
		"advanced": {"cache: {ttl: 10m}\nparams:\n  temperature: 0.1   # steady\n"}, "action": {"preview"}}
	res, body := h.do("POST", "/endpoints/new", c, form)
	if res.StatusCode != 200 || !strings.Contains(body, "The endpoint is valid") {
		t.Fatalf("preview: %d %s", res.StatusCode, body[strings.Index(body, "page-body"):][:400])
	}
	form.Set("action", "save")
	res, _ = h.do("POST", "/endpoints/new", c, form)
	if res.StatusCode != 303 || res.Header.Get("Location") != "/endpoints/faq?done=endpoint" {
		t.Fatalf("save: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	file := filepath.Join(filepath.Dir(path), "endpoints", "faq.yaml")
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"model: openai:gpt-4.1-mini", "template: 'Answer: {{ question }}'", "question:", "type: text",
		"max_length: 500", "temperature: 0.1 # steady"} {
		if !strings.Contains(string(got), want) {
			t.Errorf("file misses %q:\n%s", want, got)
		}
	}
	if _, ok := h.snap.Endpoints.Get("faq"); !ok {
		t.Error("the gateway must serve it after the save")
	}
	for name, want := range map[string]string{"faq": "exists already", "ticket": "exists already", "Bad": "lowercase letters"} {
		form.Set("name", name)
		if res, body := h.do("POST", "/endpoints/new", c, form); res.StatusCode != 422 || !strings.Contains(body, want) {
			t.Errorf("%s: %d", name, res.StatusCode)
		}
	}
	form.Set("name", "other")
	form.Set("advanced", "model: x\n")
	if res, body := h.do("POST", "/endpoints/new", c, form); res.StatusCode != 422 || !strings.Contains(body, "the form has a field for the rest") {
		t.Errorf("advanced key: %d", res.StatusCode)
	}
}

func TestEditInlineEndpoint(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, endpointsConfig)
	c := h.signIn("admin", testPassword)
	_, page := h.do("GET", "/endpoints/ticket/edit", c, nil)
	base := baseRe.FindStringSubmatch(page)[1]
	form := url.Values{"csrf": {h.csrf(c)}, "base": {base}, "model": {"openai:gpt-4.1"},
		"system": {"You summarise tickets for {{ product }}."}, "template": {"Ticket: {{ body }}"},
		"var_name": {"body", "product"}, "var_type": {"text", "string"}, "var_required": {"", ""}, "var_default": {"", "PromptGate"},
		"var_max_length": {"200", ""}, "action": {"save"}}
	if res, _ := h.do("POST", "/endpoints/ticket/edit", c, form); res.StatusCode != 303 {
		t.Fatalf("save: %d", res.StatusCode)
	}
	got, _ := os.ReadFile(path)
	want := strings.Replace(endpointsConfig, "openai:gpt-4.1-mini   # cheap", "openai:gpt-4.1 # cheap", 1)
	if string(got) != want {
		t.Errorf("only the model line may change:\n%s", got)
	}
	// A template using an unknown variable is refused, the file stays.
	form.Set("base", baseRe.FindStringSubmatch(mustPage(t, h, c, "/endpoints/ticket/edit"))[1])
	form.Set("template", "{{ nope }}")
	if res, body := h.do("POST", "/endpoints/ticket/edit", c, form); res.StatusCode != 422 || !strings.Contains(body, "nope") {
		t.Errorf("invalid: %d", res.StatusCode)
	}
	if again, _ := os.ReadFile(path); string(again) != want {
		t.Error("a refused edit must not write")
	}
}

func TestEditKeepsEndpointMCP(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, strings.Replace(endpointsConfig, "      body: {type: text, max_length: 200}\n",
		"      body: {type: text, max_length: 200}\n    mcp: false\n", 1))
	c := h.signIn("admin", testPassword)
	page := mustPage(t, h, c, "/endpoints/ticket/edit")
	if !strings.Contains(page, "mcp: false") {
		t.Fatal("the editor must show mcp under other settings")
	}
	form := url.Values{"csrf": {h.csrf(c)}, "base": {baseRe.FindStringSubmatch(page)[1]}, "model": {"openai:gpt-4.1"},
		"system": {"You summarise tickets for {{ product }}."}, "template": {"Ticket: {{ body }}"},
		"var_name": {"body", "product"}, "var_type": {"text", "string"}, "var_required": {"", ""}, "var_default": {"", "PromptGate"},
		"var_max_length": {"200", ""}, "advanced": {"mcp: false\n"}, "action": {"save"}}
	if res, _ := h.do("POST", "/endpoints/ticket/edit", c, form); res.StatusCode != 303 {
		t.Fatalf("save: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "mcp: false") || !strings.Contains(string(got), "openai:gpt-4.1 ") {
		t.Errorf("an edit keeps mcp: false:\n%s", got)
	}
}

func mustPage(t *testing.T, h *harness, c *http.Cookie, p string) string {
	t.Helper()
	_, body := h.do("GET", p, c, nil)
	return body
}

func TestEndpointActions(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, endpointsConfig)
	dir := filepath.Join(filepath.Dir(path), "endpoints")
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "chat.yaml"), []byte("# chat\nmodel: m\n"), 0o600)
	_ = h.u.opts.Reload(context.Background())
	c := h.signIn("admin", testPassword)
	csrf := url.Values{"csrf": {h.csrf(c)}}

	if res, _ := h.do("POST", "/endpoints/chat/disable", c, csrf); res.Header.Get("Location") != "/endpoints/chat?done=disabled" {
		t.Fatalf("disable: %v", res.Header)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "chat.yaml")); string(got) != "# chat\nmodel: m\ndisabled: true\n" {
		t.Errorf("disabled file: %q", got)
	}
	if e, _ := h.snap.Endpoints.Get("chat"); !e.Config.Disabled {
		t.Error("reloaded disabled")
	}
	h.do("POST", "/endpoints/chat/enable", c, csrf)
	if got, _ := os.ReadFile(filepath.Join(dir, "chat.yaml")); string(got) != "# chat\nmodel: m\n" {
		t.Errorf("enabled file: %q", got)
	}
	if res, _ := h.do("POST", "/endpoints/chat/delete", c, csrf); res.Header.Get("Location") != "/endpoints?done=deleted" {
		t.Errorf("delete file: %v", res.Header)
	}
	if exists(filepath.Join(dir, "chat.yaml")) {
		t.Error("the file must be gone")
	}
	h.do("POST", "/endpoints/ticket/delete", c, csrf)
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "ticket") || !strings.Contains(string(got), "# my gateway") {
		t.Errorf("inline delete: %s", got)
	}
	if res, _ := h.do("POST", "/endpoints/ticket/frobnicate", c, csrf); res.StatusCode != 404 {
		t.Errorf("unknown action: %d", res.StatusCode)
	}
}

func TestEndpointVersions(t *testing.T) {
	h := newHarness(t, "")
	liveConfig(t, h, endpointsConfig)
	cur, _ := h.snap.Endpoints.Get("ticket")
	old := cur.Config
	old.Model = "openai:gpt-4o-mini"
	oldJSON, _ := json.Marshal(old)
	curJSON, _ := json.Marshal(cur.Config)
	w, err := store.Open(h.db, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_ = w.RecordVersions([]store.Version{{Endpoint: "ticket", Version: "aaaaaaaaaaaa", FirstSeen: h.now.Add(-time.Hour), Config: oldJSON},
		{Endpoint: "ticket", Version: cur.Version, FirstSeen: h.now, Config: curJSON}})
	_ = w.Close()
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/endpoints/ticket?diff=aaaaaaaaaaaa", c, nil)
	if !strings.Contains(body, "running") || !strings.Contains(body, "- model: openai:gpt-4o-mini") || !strings.Contains(body, "&#43; model: openai:gpt-4.1-mini") {
		t.Error("versions and diff")
	}
	res, _ := h.do("POST", "/endpoints/ticket/restore", c, url.Values{"csrf": {h.csrf(c)}, "version": {"aaaaaaaaaaaa"}})
	if res.Header.Get("Location") != "/endpoints/ticket?done=restored" {
		t.Fatalf("restore: %d %v", res.StatusCode, res.Header)
	}
	if e, _ := h.snap.Endpoints.Get("ticket"); e.Config.Model != "openai:gpt-4o-mini" {
		t.Errorf("restored model %s", e.Config.Model)
	}
	if res, _ := h.do("POST", "/endpoints/ticket/restore", c, url.Values{"csrf": {h.csrf(c)}, "version": {"nope"}}); res.StatusCode != 500 {
		t.Errorf("unknown version: %d", res.StatusCode)
	}
}
