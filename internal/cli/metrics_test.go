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

var metricsRe = regexp.MustCompile(`metrics\s+(http://\S+)`)

func scrape(t *testing.T, url, token string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestStartServesMetrics(t *testing.T) {
	g := startGateway(t, "metrics:\n  path: /m\n  token: s3cret\n", "--metrics", "0.0.0.0:0")
	m := metricsRe.FindStringSubmatch(g.out.String())
	if m == nil || !strings.HasSuffix(m[1], "/m") || strings.Contains(m[1], "0.0.0.0") {
		t.Fatalf("banner lacks a usable metrics URL:\n%s", g.out)
	}
	req, _ := http.NewRequest("POST", "http://"+g.addr+"/v1/chat/completions", strings.NewReader(`{"model":"mock-1"}`))
	req.Header.Set("Authorization", "Bearer sk-client")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()

	if code, _ := scrape(t, m[1], ""); code != http.StatusUnauthorized {
		t.Errorf("scrape without token: %d", code)
	}
	want := `promptgate_requests_total{route="/v1/chat/completions",provider="openai",model="mock-1",key="",status="200"} 1`
	var body string
	for i := 0; i < 50 && !strings.Contains(body, want); i++ {
		_, body = scrape(t, m[1], "s3cret") // the collector records asynchronously
	}
	if !strings.Contains(body, want) || !strings.Contains(body, "promptgate_requests_in_flight 0") {
		t.Errorf("metrics:\n%s", body)
	}
	if code, _ := scrape(t, "http://"+g.addr+"/m", "s3cret"); code != http.StatusNotFound {
		t.Errorf("metrics must not be served on the API port: %d", code)
	}
	if err := g.stop(); err != nil {
		t.Errorf("start returned %v", err)
	}
	if strings.Contains(g.errs.String(), "without a token") {
		t.Errorf("token is set; no warning expected: %s", g.errs)
	}
}

func TestStartMetricsPortInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	h := newHarness(t, nil)
	if code := h.run("start", "--listen", "127.0.0.1:0", "--ui", "off", "--metrics", busy.Addr().String()); code != 1 ||
		!strings.Contains(h.err.String(), "metrics.listen") {
		t.Errorf("a busy metrics port must fail start: %d %s", code, h.err)
	}
}

func TestStartWarnsOnOpenMetrics(t *testing.T) {
	g := startGateway(t, "", "--metrics", "0.0.0.0:0")
	if err := g.stop(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(g.errs.String(), "without a token") {
		t.Errorf("missing warning: %s", g.errs)
	}
}
