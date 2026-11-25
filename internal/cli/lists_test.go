// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

// A gateway reads keyword lists from a file (relative to the config,
// watched like it) and from a URL (fetched at start, kept on disk).
func TestGuardrailListsFromFileAndURL(t *testing.T) {
	old := watchInterval
	watchInterval = 20 * time.Millisecond
	t.Cleanup(func() { watchInterval = old })
	mock := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	defer mock.Close()
	var auth string
	terms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"terms": ["Project Nova"]}`))
	}))
	defer terms.Close()

	h := newHarness(t, map[string]string{"TERMS_TOKEN": "t0ken"})
	_ = os.WriteFile(filepath.Join(h.home, "codenames.txt"), []byte("# internal code names\nAtlas\n"), 0o600)
	cfg := filepath.Join(h.home, "pg.yaml")
	_ = os.WriteFile(cfg, []byte(`server: {listen: 127.0.0.1:0}
providers:
  openai: {base_url: `+mock.URL+`/v1}
guardrails:
  keywords:
    lists:
      - file: codenames.txt
      - url: `+terms.URL+`/terms?key=s3cret
        headers: {Authorization: "Bearer ${TERMS_TOKEN}"}
        field: terms
        format: json
`), 0o600)
	g := runGateway(t, h, cfg)
	defer g.stop()
	// No keep-alive: the polling below leaves no spare connection for
	// the shutdown to wait on.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	ask := func(text string) int {
		req, _ := http.NewRequest("POST", "http://"+g.addr+"/v1/chat/completions",
			strings.NewReader(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"`+text+`"}]}`))
		req.Header.Set("Authorization", "Bearer sk-client")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if ask("Status of Atlas?") != 422 || ask("Status of project nova?") != 422 || ask("Status of Zeta?") != 200 {
		t.Fatal("lists not applied")
	}
	if auth != "Bearer t0ken" {
		t.Errorf("header from the environment: %q", auth)
	}

	// The file changes: the next requests see it, no restart.
	_ = os.WriteFile(filepath.Join(h.home, "codenames.txt"), []byte("Atlas\nZeta\n"), 0o600)
	waitFor(t, func() bool { return ask("Status of Zeta?") == 422 })

	h.app.Out, h.app.Err = h.out, h.err
	if code := h.run("--config", cfg, "lists"); code != 0 {
		t.Fatal(h.err.String())
	}
	out := h.out.String()
	for _, want := range []string{"guardrails  keywords  " + filepath.Join(h.home, "codenames.txt"), "2        ", terms.URL + "/terms", "1        ", "ok"} {
		if !strings.Contains(out, want) {
			t.Errorf("lists: missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "s3cret") {
		t.Errorf("lists shows the URL's query:\n%s", out)
	}
	if code := h.run("--config", cfg, "lists", "--check", "--json"); code != 0 {
		t.Fatal(h.err.String())
	}
	var rows []listRow
	if err := json.Unmarshal(h.out.Bytes(), &rows); err != nil || len(rows) != 2 || rows[1].Status != "ok (fetched now)" || rows[1].Entries != 1 {
		t.Errorf("--check: %v %s", err, h.out)
	}
}

// A required URL that can't be fetched stops the start; an optional one
// starts without its entries.
func TestRequiredListStopsStart(t *testing.T) {
	down := httptest.NewServer(http.NotFoundHandler())
	defer down.Close()
	h := newHarness(t, nil)
	cfg := filepath.Join(h.home, "pg.yaml")
	_ = os.WriteFile(cfg, []byte("server: {listen: 127.0.0.1:0}\nguardrails:\n  keywords:\n    lists: [{url: "+down.URL+", required: true}]\n"), 0o600)
	if code := h.run("--config", cfg, "start"); code == 0 || !strings.Contains(h.err.String(), "HTTP 404") {
		t.Errorf("required: %d %s", code, h.err)
	}
	_ = os.WriteFile(cfg, []byte("server: {listen: 127.0.0.1:0}\nguardrails:\n  keywords:\n    lists: [{url: "+down.URL+"}]\n"), 0o600)
	if code := h.run("--config", cfg, "validate"); code != 0 {
		t.Errorf("optional, not fetched: %s", h.err)
	}
	if code := h.run("--config", cfg, "lists"); code != 0 || !strings.Contains(h.out.String(), "not fetched yet") {
		t.Errorf("lists: %s %s", h.out, h.err)
	}
}
