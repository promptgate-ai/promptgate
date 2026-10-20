// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func newUI(t *testing.T, mount string) *UI {
	t.Helper()
	u, err := New(Options{Mount: mount})
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func get(t *testing.T, h http.Handler, method, path string) (*http.Response, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	res := rec.Result()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestHomePage(t *testing.T) {
	res, body := get(t, newUI(t, ""), "GET", "/")
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("%d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if res.Header.Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if res.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("pages must not be cached: %q", res.Header.Get("Cache-Control"))
	}
	for _, want := range []string{"<title>Dashboard · PromptGate</title>", `class="nav-item active"`, `aria-current="page"`, `id="confirm"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
}

var staticRe = regexp.MustCompile(`(?:href|src)="(/[^"]*static/[^"]+)"`)

func TestAssetsAreHashedAndCached(t *testing.T) {
	for _, mount := range []string{"", "/ui"} {
		u := newUI(t, mount)
		_, body := get(t, u, "GET", mount+"/")
		urls := staticRe.FindAllStringSubmatch(body, -1)
		if len(urls) < 4 {
			t.Fatalf("%q: asset links %v", mount, urls)
		}
		for _, m := range urls {
			if !strings.HasPrefix(m[1], mount+"/static/") {
				t.Errorf("%q: link %s outside the mount", mount, m[1])
			}
			res, b := get(t, u, "GET", m[1])
			if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") || len(b) == 0 {
				t.Errorf("%s: %d %q", m[1], res.StatusCode, res.Header.Get("Cache-Control"))
			}
		}
	}
	u := newUI(t, "")
	if res, _ := get(t, u, "GET", "/static/app.0000000000.css"); res.StatusCode != 404 {
		t.Errorf("a stale hash must 404, got %d", res.StatusCode)
	}
}

func TestCSSPointsAtHashedFonts(t *testing.T) {
	u := newUI(t, "")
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
	u := newUI(t, "")
	res, body := get(t, u, "GET", "/nope")
	if res.StatusCode != 404 || !strings.Contains(body, "This page doesn't exist") {
		t.Errorf("404 page: %d", res.StatusCode)
	}
	if res, _ := get(t, u, "POST", "/"); res.StatusCode != 405 {
		t.Errorf("POST: %d", res.StatusCode)
	}
	if res, _ := get(t, u, "HEAD", "/"); res.StatusCode != 200 {
		t.Errorf("HEAD: %d", res.StatusCode)
	}
}

// The CSP forbids inline scripts, inline styles and event attributes;
// a page using them would break silently in the browser.
var cspViolation = regexp.MustCompile(`(?i)\sstyle=|\son[a-z]+=|<script>|<script(?:\s+[a-z-]+(?:="[^"]*")?)*\s*>[^<]`)

func TestPagesKeepTheCSP(t *testing.T) {
	u := newUI(t, "")
	for name, p := range u.pages {
		var buf bytes.Buffer
		if err := p.Execute(&buf, page{Title: name, Nav: nav, Flash: []flash{{"error", "x"}}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if m := cspViolation.FindString(buf.String()); m != "" {
			t.Errorf("%s: %q breaks the CSP", name, m)
		}
	}
}
