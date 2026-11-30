// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/store"
)

var shownPassword = regexp.MustCompile(`<pre>([A-Za-z0-9]{20})</pre>`)

func TestSettingsAndUsers(t *testing.T) {
	h := newHarness(t, "")
	liveConfig(t, h, "version: 1\n")
	c := h.signIn("admin", testPassword)
	csrf := url.Values{"csrf": {h.csrf(c)}}
	_, body := h.do("GET", "/settings", c, nil)
	for _, want := range []string{"Version", "Config file", "promptgate.yaml", ".promptgate-backups", `<span class="chip">you</span>`} {
		if !strings.Contains(body, want) {
			t.Errorf("settings misses %q", want)
		}
	}
	res, body := h.do("POST", "/settings/users", c, url.Values{"csrf": csrf["csrf"], "name": {"bob"}})
	pw := shownPassword.FindStringSubmatch(body)
	if res.StatusCode != 200 || pw == nil || !strings.Contains(body, "must choose a password") {
		t.Fatalf("add: %d", res.StatusCode)
	}
	h.signIn("bob", pw[1]) // works, must change
	for name, want := range map[string]string{"bob": "exists already", "bad name": "Names use"} {
		if res, body := h.do("POST", "/settings/users", c, url.Values{"csrf": csrf["csrf"], "name": {name}}); res.StatusCode != 422 || !strings.Contains(body, want) || shownPassword.MatchString(body) {
			t.Errorf("%q: %d", name, res.StatusCode)
		}
	}
	res, body = h.do("POST", "/settings/users/bob/reset", c, csrf)
	if again := shownPassword.FindStringSubmatch(body); res.StatusCode != 200 || again == nil || again[1] == pw[1] {
		t.Fatalf("reset: %d", res.StatusCode)
	} else {
		h.signIn("bob", again[1])
	}
	for _, p := range []string{"/settings/users/admin/reset", "/settings/users/admin/remove"} {
		if res, _ := h.do("POST", p, c, csrf); res.StatusCode != 422 {
			t.Errorf("%s on yourself: %d", p, res.StatusCode)
		}
	}
	if res, _ := h.do("POST", "/settings/users/bob/remove", c, csrf); res.Header.Get("Location") != "/settings?done=user_removed" {
		t.Errorf("remove: %d", res.StatusCode)
	}
	for _, p := range []string{"/settings/users/ghost/reset", "/settings/users/bob/explode"} {
		if res, _ := h.do("POST", p, c, csrf); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	log := h.audited(10)
	var acts []string
	for _, e := range log {
		acts = append(acts, e.Action)
	}
	if !strings.Contains(strings.Join(acts, ","), "user.deleted") || !strings.Contains(strings.Join(acts, ","), "user.password_reset") {
		t.Errorf("audited: %v", acts)
	}
	if _, body := h.do("GET", "/settings/licenses", c, nil); !strings.Contains(body, "Space Grotesk") {
		t.Error("licenses")
	}
}

func TestAuditTrail(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	for i := range pageSize + 3 {
		_ = h.trail.Record(context.Background(), audit.Entry{Actor: "cli", Action: "user.created", Detail: fmt.Sprint("u", i)})
	}
	_, body := h.do("GET", "/settings/audit", c, nil)
	if !strings.Contains(body, "Older entries") || !strings.Contains(body, "<option>auth.login</option>") {
		t.Fatal("paging and action filter")
	}
	_, body = h.do("GET", "/settings/audit?action=auth.login", c, nil)
	if strings.Contains(body, `class="chip">user.created<`) || !strings.Contains(body, `class="chip">auth.login<`) {
		t.Error("filter by action")
	}
	older := regexp.MustCompile(`href="(/settings/audit\?before=\d+)"`).FindStringSubmatch(mustPage(t, h, c, "/settings/audit"))
	if _, body := h.do("GET", older[1], c, nil); strings.Count(body, "<tr><td class=\"mono small\"") != 4 {
		t.Errorf("second page")
	}
}

func TestPricing(t *testing.T) {
	h := newHarness(t, "")
	path := liveConfig(t, h, "# prices\nversion: 1\n")
	e := request(h.now, "mystery-1", "", 200, "10")
	e.Provider, e.Preset = "groq", "groq"
	w, err := store.Open(h.db, store.Options{}) // no prices: unpriced
	if err != nil {
		t.Fatal(err)
	}
	w.Observe(e)
	_ = w.Close()
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/settings/pricing?q=gpt-4o-mini", c, nil)
	if !strings.Contains(body, ">openai/gpt-4o-mini<") || strings.Contains(body, "anthropic/") {
		t.Error("search")
	}
	if !strings.Contains(body, "groq/mystery-1") || !strings.Contains(body, "Set a price") {
		t.Error("unpriced models are listed")
	}
	base := baseRe.FindStringSubmatch(body)[1]
	set := url.Values{"csrf": {h.csrf(c)}, "base": {base}, "key": {"groq/mystery-1"}, "input": {"0.5"}, "output": {"$1.5"}}
	if res, body := h.do("POST", "/settings/pricing", c, set); res.StatusCode != 303 {
		t.Fatalf("set: %d %s", res.StatusCode, body)
	}
	got, _ := os.ReadFile(path)
	if !strings.Contains(string(got), "groq/mystery-1: {input: 0.5, output: 1.5}") {
		t.Errorf("file:\n%s", got)
	}
	if p, ok := h.snap.Pricing.Lookup("groq", "mystery-1"); !ok || p.Output != 1.5 {
		t.Error("the gateway prices it at once")
	}
	_, body = h.do("GET", "/settings/pricing?q=mystery", c, nil)
	if !strings.Contains(body, "override") {
		t.Error("marked as override")
	}
	for k, v := range map[string]string{"key": "nope", "input": "cheap"} {
		bad := url.Values{"csrf": set["csrf"], "base": {baseRe.FindStringSubmatch(body)[1]}, "key": {"groq/x"}, "input": {"1"}}
		bad.Set(k, v)
		if res, _ := h.do("POST", "/settings/pricing", c, bad); res.StatusCode != 422 {
			t.Errorf("%s=%s: %d", k, v, res.StatusCode)
		}
	}
	rm := url.Values{"csrf": set["csrf"], "base": {baseRe.FindStringSubmatch(body)[1]}, "key": {"groq/mystery-1"}, "remove": {"1"}}
	h.do("POST", "/settings/pricing", c, rm)
	if got, _ := os.ReadFile(path); strings.Contains(string(got), "pricing") || !strings.Contains(string(got), "# prices") {
		t.Errorf("removed:\n%s", got)
	}
}

// TestSettingsShowTelemetry: off, then where it goes and what was sent.
func TestSettingsShowTelemetry(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	if _, body := h.do("GET", "/settings", c, nil); !strings.Contains(body, "telemetry.otlp.endpoint") {
		t.Error("off: no hint")
	}
	cfg := config.Default()
	cfg.Telemetry.OTLP.Endpoint = "http://otel:4318"
	h.setConfig(cfg)
	h.u.opts.Telemetry = func() map[string]metrics.OTLPCounts {
		return map[string]metrics.OTLPCounts{"spans": {Sent: 1200, Dropped: 3}, "metrics": {Sent: 40}}
	}
	_, body := h.do("GET", "/settings", c, nil)
	for _, want := range []string{"http://otel:4318 (http/protobuf)", "100% sampled · 1,200 sent · 3 dropped", "every 1m0s · 40 sent", ">off<"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q", want)
		}
	}
}
