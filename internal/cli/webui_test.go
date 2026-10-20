// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var uiRe = regexp.MustCompile(`web UI\s+(http://\S+)`)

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
	g := startGateway(t, "")
	m := uiRe.FindStringSubmatch(g.out.String())
	if m == nil {
		t.Fatalf("no UI in the banner:\n%s", g.out)
	}
	if strings.Contains(m[1], g.addr) {
		t.Errorf("the UI must have its own port: %s vs %s", m[1], g.addr)
	}
	if code, body := fetch(t, m[1]); code != 200 || !strings.Contains(body, "PromptGate") {
		t.Errorf("UI: %d", code)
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
	g := startGateway(t, "ui:\n  mount: /admin\n", "--ui", "off")
	if uiRe.MatchString(g.out.String()) {
		t.Errorf("--ui off must win:\n%s", g.out)
	}
	_ = g.stop()

	g = startGatewayEnv(t, nil, "ui:\n  mount: /admin\n")
	defer func() { _ = g.stop() }()
	m := uiRe.FindStringSubmatch(g.out.String())
	if m == nil || m[1] != "http://"+displayAddr(g.addr)+"/admin/" {
		t.Fatalf("banner: %v\n%s", m, g.out)
	}
	if code, body := fetch(t, m[1]); code != 200 || !strings.Contains(body, `/admin/static/app.`) {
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

func TestStartWarnsOnOpenUI(t *testing.T) {
	g := startGateway(t, "", "--ui", "0.0.0.0:0")
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.errs.String(), "web UI is reachable beyond localhost") {
		t.Errorf("missing UI exposure warning: %s", g.errs)
	}
}
