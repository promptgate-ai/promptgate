// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

var (
	uiRe     = regexp.MustCompile(`web UI\s+(http://\S+)`)
	uiPassRe = regexp.MustCompile(`web UI sign-in\s+admin / (\S+)\s+first start: shown once \(also in (\S+)\)`)
)

func fetch(t *testing.T, url string) (int, string) {
	t.Helper()
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestStartServesTheUI(t *testing.T) {
	g := startGatewayUI(t, "")
	m := uiRe.FindStringSubmatch(g.out.String())
	if m == nil {
		t.Fatalf("no UI in the banner:\n%s", g.out)
	}
	if strings.Contains(m[1], g.addr) {
		t.Errorf("the UI must have its own port: %s vs %s", m[1], g.addr)
	}
	if code, _ := fetch(t, m[1]); code != http.StatusSeeOther {
		t.Errorf("signed out, the UI must redirect to the sign-in: %d", code)
	}
	if code, body := fetch(t, m[1]+"login"); code != 200 || !strings.Contains(body, "Sign in") {
		t.Errorf("sign-in page: %d", code)
	}
	p := uiPassRe.FindStringSubmatch(g.out.String())
	if p == nil {
		t.Fatalf("no first password in the banner:\n%s", g.out)
	}
	if b, err := os.ReadFile(p[2]); err != nil || strings.TrimSpace(string(b)) != p[1] {
		t.Errorf("password file: %q %v", b, err)
	}
	if fi, err := os.Stat(p[2]); err == nil && fi.Mode().Perm()&0o077 != 0 && filepath.Separator == '/' {
		t.Errorf("password file mode %v", fi.Mode())
	}
	// Signing in with it leads to choosing a new password.
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.PostForm(m[1]+"login", url.Values{"name": {"admin"}, "password": {p[1]}})
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.Request.URL.Path != "/account/password" {
		t.Errorf("after the first sign-in: %s", res.Request.URL)
	}
	// The API port does not serve it.
	if code, _ := fetch(t, "http://"+g.addr+"/static/app.css"); code != 404 {
		t.Errorf("UI asset on the API port: %d", code)
	}
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
}

func TestStartMountsTheUI(t *testing.T) {
	g := startGatewayUI(t, "ui:\n  mount: /admin\n", "--ui", "off")
	if uiRe.MatchString(g.out.String()) {
		t.Errorf("--ui off must win:\n%s", g.out)
	}
	_ = g.stop()

	g = startGatewayEnv(t, map[string]string{config.EnvUI: ""}, "ui:\n  mount: /admin\n") // no override: the file decides
	defer func() { _ = g.stop() }()
	m := uiRe.FindStringSubmatch(g.out.String())
	if m == nil || m[1] != "http://"+displayAddr(g.addr)+"/admin/" {
		t.Fatalf("banner: %v\n%s", m, g.out)
	}
	if code, body := fetch(t, m[1]+"login"); code != 200 || !strings.Contains(body, `/admin/static/app.`) {
		t.Errorf("mounted UI: %d", code)
	}
	if code, _ := fetch(t, "http://"+g.addr+"/admin"); code != http.StatusMovedPermanently {
		t.Errorf("/admin must redirect to /admin/: %d", code)
	}
	// The proxy still answers next to it.
	if code, _ := fetch(t, "http://"+g.addr+"/healthz"); code != 200 {
		t.Errorf("healthz: %d", code)
	}
}

func TestStartFailsOnBusyUIPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	h := newHarness(t, nil)
	if code := h.run("start", "--listen", "127.0.0.1:0", "--ui", busy.Addr().String()); code != 1 ||
		!strings.Contains(h.err.String(), "ui.listen") {
		t.Errorf("a busy UI port must fail start: %d %s", code, h.err)
	}
}

func TestUINeedsTheStore(t *testing.T) {
	g := startGatewayUI(t, "logging:\n  store: off\n")
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if uiRe.MatchString(g.out.String()) || !strings.Contains(g.errs.String(), "web UI off") {
		t.Errorf("without a store the UI is off with a notice:\n%s\n%s", g.out, g.errs)
	}
}

func TestForgetInitialPassword(t *testing.T) {
	f := filepath.Join(t.TempDir(), initialPasswordFile)
	_ = os.WriteFile(f, []byte("x"), 0o600)
	forgetInitialPassword(f, "bob")
	if _, err := os.Stat(f); err != nil {
		t.Error("another user's change keeps the file")
	}
	forgetInitialPassword(f, "admin")
	forgetInitialPassword(f, "admin") // already gone: no error
	if _, err := os.Stat(f); err == nil {
		t.Error("admin's change removes the file")
	}
}

func TestStartWarnsOnOpenUI(t *testing.T) {
	g := startGatewayUI(t, "", "--ui", "0.0.0.0:0")
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.errs.String(), "web UI is reachable beyond localhost") {
		t.Errorf("missing UI exposure warning: %s", g.errs)
	}
}
