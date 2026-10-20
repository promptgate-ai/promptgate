// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// uiClient signs in as the first admin and chooses a new password.
func uiClient(t *testing.T, g *runningGateway) (*http.Client, string) {
	t.Helper()
	m, p := uiRe.FindStringSubmatch(g.out.String()), uiPassRe.FindStringSubmatch(g.out.String())
	if m == nil || p == nil {
		t.Fatalf("no UI or password in the banner:\n%s", g.out)
	}
	base := strings.TrimSuffix(m[1], "/")
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	res, err := c.PostForm(base+"/login", url.Values{"name": {"admin"}, "password": {p[1]}})
	if err != nil {
		t.Fatal(err)
	}
	body := read(t, res)
	csrf := regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(body)[1]
	res, err = c.PostForm(base+"/account/password", url.Values{"csrf": {csrf}, "current": {p[1]},
		"new": {"a brand new password"}, "confirm": {"a brand new password"}})
	if err != nil || res.Request.URL.Path != "/" {
		t.Fatalf("password change: %v %v", err, res.Request.URL)
	}
	read(t, res)
	return c, base
}

func read(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditConfigFromTheUI(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	g := startGatewayUI(t, "")
	defer func() { _ = g.stop() }()
	c, base := uiClient(t, g)

	res, err := c.Get(base + "/config")
	if err != nil {
		t.Fatal(err)
	}
	page := read(t, res)
	form := url.Values{
		"csrf":    {regexp.MustCompile(`name="csrf-token" content="([^"]+)"`).FindStringSubmatch(page)[1]},
		"base":    {regexp.MustCompile(`name="base" value="([^"]*)"`).FindStringSubmatch(page)[1]},
		"action":  {"save"},
		"content": nil,
	}
	before, _ := os.ReadFile(g.cfgPath)
	form.Set("content", string(before)+"models:\n  fast: {provider: openai, model: mock-1}\n")
	res, err = c.PostForm(base+"/config", form)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(t, res); res.Request.URL.RawQuery != "done=config" {
		t.Fatalf("save went to %s:\n%s", res.Request.URL, body)
	}

	// The alias works at once: the save reloaded the gateway.
	req, _ := http.NewRequest("POST", "http://"+g.addr+"/v1/chat/completions", strings.NewReader(`{"model":"fast"}`))
	req.Header.Set("Authorization", "Bearer sk-client")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := read(t, res); res.StatusCode != 200 {
		t.Fatalf("alias after save: %d %s", res.StatusCode, body)
	}
	time.Sleep(10 * watchInterval) // the file watcher sees the write too
	if n := strings.Count(g.errs.String(), "config reloaded"); n != 1 {
		t.Errorf("one save must reload once, got %d:\n%s", n, g.errs)
	}

	// An invalid file is refused and not written.
	form.Set("base", regexp.MustCompile(`name="base" value="([^"]*)"`).FindStringSubmatch(mustGet(t, c, base+"/config"))[1])
	form.Set("content", "providers:\n  openai:\n    base_url: nope\n")
	res, _ = c.PostForm(base+"/config", form)
	if body := read(t, res); res.StatusCode != 422 || !strings.Contains(body, "base_url") {
		t.Errorf("invalid config: %d", res.StatusCode)
	}
	if now, _ := os.ReadFile(g.cfgPath); !strings.Contains(string(now), "fast:") {
		t.Error("the invalid file must not be written")
	}
}

func mustGet(t *testing.T, c *http.Client, u string) string {
	t.Helper()
	res, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	return read(t, res)
}
