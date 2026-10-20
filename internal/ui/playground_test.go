// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/pipeline"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// withGateway attaches a real pipeline in front of a mock provider; the
// config also has the ticket endpoint. It returns the config's path and
// the events the gateway observed.
func withGateway(t *testing.T, h *harness, extra string) (string, *[]event.Event) {
	t.Helper()
	mock := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	t.Cleanup(mock.Close)
	path := liveConfig(t, h, "providers:\n  openai:\n    base_url: "+mock.URL+"/v1\n    api_key: sk-server\n"+extra+
		strings.ReplaceAll(endpointsConfig, "openai:gpt-4.1-mini", "openai:mock-1"))
	var seen []event.Event
	eng := pipeline.New(func() *snapshot.Snapshot { return h.snap }, proxy.NewForwarder(proxy.NewPool()),
		func(e event.Event) { seen = append(seen, e) })
	mux := http.NewServeMux()
	eng.Register(mux, "/", pipeline.AgentProxyRoutes)
	eng.Register(mux, "/gw", pipeline.GatewayRoutes)
	h.u.opts.Gateway = mux
	h.u.opts.Cost = func(event.Event) (float64, bool) { return 0.0042, true }
	return path, &seen
}

// run posts to the playground and returns the deltas and the outcome.
func run(t *testing.T, h *harness, c *http.Cookie, req map[string]any) (string, outcome, int) {
	t.Helper()
	b, _ := json.Marshal(req)
	r := httptest.NewRequest("POST", "/playground/run", strings.NewReader(string(b)))
	r.Header.Set("X-CSRF-Token", h.csrf(c))
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	h.u.ServeHTTP(rec, r)
	if rec.Code != 200 {
		return rec.Body.String(), outcome{}, rec.Code
	}
	var answer strings.Builder
	var out outcome
	sc := bufio.NewScanner(rec.Body)
	var name string
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "event: "):
			name = l[7:]
		case strings.HasPrefix(l, "data: ") && name == "delta":
			var s string
			_ = json.Unmarshal([]byte(l[6:]), &s)
			answer.WriteString(s)
		case strings.HasPrefix(l, "data: ") && name == "done":
			_ = json.Unmarshal([]byte(l[6:]), &out)
		}
	}
	return answer.String(), out, 200
}

func TestPlaygroundRuns(t *testing.T) {
	h := newHarness(t, "")
	_, seen := withGateway(t, h, "")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/playground", c, nil)
	for _, want := range []string{`data-playground="/playground/run"`, `name="var:body"`, `<option selected>ticket</option>`, "ui:admin"} {
		if !strings.Contains(body, want) {
			t.Errorf("page misses %q", want)
		}
	}
	answer, out, code := run(t, h, c, map[string]any{"mode": "model", "model": "openai:mock-1", "prompt": "hi", "stream": true, "user": "alice"})
	if code != 200 || out.Status != 200 || answer == "" || out.Key != "ui:admin" || out.Cost != "<$0.01" || out.Output == 0 {
		t.Fatalf("streamed model run: %d %q %+v", code, answer, out)
	}
	if e := (*seen)[len(*seen)-1]; e.Key != "ui:admin" || e.User != "alice" {
		t.Errorf("the gateway logs it as ui:admin for alice: %+v", e)
	}
	answer, out, _ = run(t, h, c, map[string]any{"mode": "endpoint", "endpoint": "ticket", "variables": map[string]string{"body": "Printer on fire"}})
	if out.Status != 200 || answer == "" || out.Model != "openai:mock-1" {
		t.Errorf("endpoint run: %q %+v", answer, out)
	}
	_, out, _ = run(t, h, c, map[string]any{"mode": "endpoint", "endpoint": "ticket", "variables": map[string]string{}})
	if out.Status != 400 || !strings.Contains(out.Error, "body is required") {
		t.Errorf("refused variables: %+v", out)
	}
	for _, bad := range []map[string]any{
		{"mode": "raw", "path": "/healthz", "body": "{}"},
		{"mode": "raw", "path": "/v1/chat/completions", "body": "{"},
		{"mode": "model"},
		{"mode": "endpoint", "endpoint": "nope"},
		{"mode": "what"},
	} {
		if _, _, code := run(t, h, c, bad); code != 422 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	r := httptest.NewRequest("POST", "/playground/run", strings.NewReader(`{"mode":"model"}`))
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	h.u.ServeHTTP(rec, r)
	if rec.Code != 403 {
		t.Errorf("without CSRF: %d", rec.Code)
	}
}

func TestPlaygroundPassthroughAndReplay(t *testing.T) {
	h := newHarness(t, "")
	withGateway(t, h, "auth:\n  mode: passthrough\nlogging:\n  bodies: true\n")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/playground", c, nil)
	if !strings.Contains(body, `name="provider_key"`) {
		t.Error("passthrough asks for a provider key")
	}
	_, out, _ := run(t, h, c, map[string]any{"mode": "model", "model": "openai:mock-1", "prompt": "hi", "provider_key": "sk-mine"})
	if out.Status != 200 || out.Key != "" {
		t.Errorf("with the user's own key: %+v", out)
	}
	e := request(h.now, "mock-1", "", 200, "1")
	e.Ext().RequestBody = []byte(`{"model":"mock-1","messages":[{"role":"user","content":"again"}],"stream":true}`)
	h.logRequests(e, request(h.now, "mock-1", "", 200, "1"))
	_, list := h.do("GET", "/logs", c, nil)
	ids := rowIDRe.FindAllStringSubmatch(list, -1)
	_, body = h.do("GET", "/playground?replay="+ids[1][1], c, nil)
	if !strings.Contains(body, "openai:mock-1") || !strings.Contains(body, "&#34;stream&#34;: false") || !strings.Contains(body, "as the provider got it") {
		t.Errorf("replay prefill missing")
	}
	_, body = h.do("GET", "/playground?replay="+ids[0][1], c, nil)
	if !strings.Contains(body, "without its body") {
		t.Error("replay without body")
	}
	_, detail := h.do("GET", "/logs/"+ids[1][1], c, nil)
	if !strings.Contains(detail, "/playground?replay="+ids[1][1]) {
		t.Error("the log entry links to its replay")
	}
}

func TestEndpointEvals(t *testing.T) {
	h := newHarness(t, "")
	path, _ := withGateway(t, h, "")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/endpoints/ticket", c, nil)
	if !strings.Contains(body, "No test cases yet") {
		t.Error("no cases yet")
	}
	_ = os.MkdirAll(filepath.Join(filepath.Dir(path), "evals"), 0o700)
	_ = os.WriteFile(filepath.Join(filepath.Dir(path), "evals", "ticket.yaml"), []byte(
		"cases:\n  - name: fine\n    variables: {body: hi}\n  - name: strict\n    variables: {body: hi}\n    expect: {contains: [nowhere-to-be-found]}\n"), 0o600)
	res, body := h.do("POST", "/endpoints/ticket/evals", c, url.Values{"csrf": {h.csrf(c)}})
	if res.StatusCode != 200 || !strings.Contains(body, "1 of 2 cases passed") || !strings.Contains(body, "missing &#34;nowhere-to-be-found&#34;") {
		t.Errorf("evals: %d", res.StatusCode)
	}
	_ = os.WriteFile(filepath.Join(filepath.Dir(path), "evals", "ticket.yaml"), []byte("cases: [\n"), 0o600)
	if _, body := h.do("GET", "/endpoints/ticket", c, nil); !strings.Contains(body, "ticket.yaml") || !strings.Contains(body, "alert err") {
		t.Error("a broken cases file is shown")
	}
}

func TestRelayParsesStreams(t *testing.T) {
	var got []string
	r := &relay{onDelta: func(s string) { got = append(got, s) }}
	r.Header().Set("Content-Type", "text/event-stream")
	for _, part := range []string{"data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n", "\ndata: {\"choi", "ces\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n",
		"event: content_block_delta\ndata: {\"delta\":{\"text\":\"!\"}}\n\n", "data: [DONE]\n\n"} {
		_, _ = r.Write([]byte(part))
	}
	if strings.Join(got, "|") != "Hel|lo|!" || r.answer.String() != "Hello!" || r.code() != 200 {
		t.Errorf("deltas %v answer %q", got, r.answer.String())
	}
	b := &relay{}
	b.WriteHeader(502)
	_, _ = b.Write([]byte("bad"))
	if b.sse || b.code() != 502 || b.buf.String() != "bad" {
		t.Error("an error is buffered")
	}
}
