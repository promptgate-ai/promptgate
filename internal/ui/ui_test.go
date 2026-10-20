// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

func TestHomePage(t *testing.T) {
	h := newHarness(t, "")
	res, body := h.do("GET", "/", h.signIn("admin", testPassword), nil)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("%d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for _, hd := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if res.Header.Get(hd) == "" {
			t.Errorf("missing %s", hd)
		}
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("pages must not be cached: %q", res.Header.Get("Cache-Control"))
	}
	for _, want := range []string{"<title>Dashboard · PromptGate</title>", `class="nav-item active"`, `aria-current="page"`,
		`id="confirm"`, `<span class="avatar">A</span>`, `action="/logout"`, `name="csrf"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

var staticRe = regexp.MustCompile(`(?:href|src)="(/[^"]*static/[^"]+)"`)

func TestAssetsAreHashedAndCached(t *testing.T) {
	for _, mount := range []string{"", "/ui"} {
		h := newHarness(t, mount)
		_, body := h.do("GET", mount+"/", h.signIn("admin", testPassword), nil)
		urls := staticRe.FindAllStringSubmatch(body, -1)
		if len(urls) < 4 {
			t.Fatalf("%q: asset links %v", mount, urls)
		}
		for _, m := range urls {
			if !strings.HasPrefix(m[1], mount+"/static/") {
				t.Errorf("%q: link %s outside the mount", mount, m[1])
			}
			// Assets need no sign-in: the sign-in page uses them.
			res, b := h.do("GET", m[1], nil, nil)
			if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") || len(b) == 0 {
				t.Errorf("%s: %d %q", m[1], res.StatusCode, res.Header.Get("Cache-Control"))
			}
		}
	}
	h := newHarness(t, "")
	if res, _ := h.do("GET", "/static/app.0000000000.css", nil, nil); res.StatusCode != 404 {
		t.Errorf("a stale hash must 404, got %d", res.StatusCode)
	}
}

func TestCSSPointsAtHashedFonts(t *testing.T) {
	u := newHarness(t, "").u
	css := u.assets.byName["app.css"]
	fonts := regexp.MustCompile(`url\("([^"]+\.woff2)"\)`).FindAllStringSubmatch(string(css.body), -1)
	if len(fonts) != 2 {
		t.Fatalf("font urls: %v", fonts)
	}
	for _, f := range fonts {
		a, ok := u.assets.byHashed[f[1]]
		if !ok || a.ctype != "font/woff2" {
			t.Errorf("%s does not resolve to a font", f[1])
		}
	}
	if css.ctype != "text/css; charset=utf-8" {
		t.Errorf("css type %q", css.ctype)
	}
	if regexp.MustCompile(`url\(\s*["']?(https?:)?//|@import`).Match(css.body) {
		t.Error("the CSS must not load anything from other hosts")
	}
}

func TestNotFoundAndMethods(t *testing.T) {
	h := newHarness(t, "")
	c := h.signIn("admin", testPassword)
	res, body := h.do("GET", "/nope", c, nil)
	if res.StatusCode != 404 || !strings.Contains(body, "This page doesn't exist") {
		t.Errorf("404 page: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/", c, nil, "X-CSRF-Token", h.csrf(c)); res.StatusCode != 405 {
		t.Errorf("POST: %d", res.StatusCode)
	}
	if res, _ := h.do("HEAD", "/", c, nil); res.StatusCode != 200 {
		t.Errorf("HEAD: %d", res.StatusCode)
	}
}

// The CSP forbids inline scripts, inline styles and event attributes;
// a page using them would break silently in the browser.
var cspViolation = regexp.MustCompile(`(?i)\sstyle=|\son[a-z]+=|<script>|<script(?:\s+[a-z-]+(?:="[^"]*")?)*\s*>[^<]`)

func TestPagesKeepTheCSP(t *testing.T) {
	u := newHarness(t, "").u
	for name, p := range u.pages {
		for _, data := range []page{
			{Title: name, Nav: nav, User: "admin", CSRF: "x", Flash: []flash{{"error", "x"}}},
			{Title: name, Guest: true, Data: loginForm{Error: "x"}},
		} {
			if name != "login" && data.Guest || name == "login" && !data.Guest {
				continue
			}
			if name == "password" {
				data.Data = passwordForm{MustChange: true, Error: "x"}
			}
			var buf bytes.Buffer
			if err := p.Execute(&buf, data); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if m := cspViolation.FindString(buf.String()); m != "" {
				t.Errorf("%s: %q breaks the CSP", name, m)
			}
		}
	}
}
