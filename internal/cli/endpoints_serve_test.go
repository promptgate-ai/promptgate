// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// The real gateway serves endpoints on /gw and as endpoint: models, and
// logs, stats and the console name the endpoint.
func TestServeEndpointsEndToEnd(t *testing.T) {
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, `endpoints:
  greet:
    model: mock-1
    template: "Say hi to {{ name }}"
    variables: { name: {} }
`)
	call := func(path, body string) (*http.Response, string) {
		req, _ := http.NewRequest("POST", "http://"+addr+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer sk-client")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return res, string(b)
	}
	res, body := call("/gw/greet", `{"variables":{"name":"Ada"}}`)
	if res.StatusCode != 200 || !strings.Contains(body, "chat.completion") || res.Header.Get("X-PromptGate-Endpoint-Version") == "" {
		t.Fatalf("/gw: %d %s", res.StatusCode, body)
	}
	if res, body := call("/v1/chat/completions", `{"model":"endpoint:greet","messages":[],"variables":{"name":"Bo"},"stream":true}`); res.StatusCode != 200 ||
		!strings.Contains(body, "data: ") {
		t.Fatalf("endpoint: model, streamed: %d %s", res.StatusCode, body)
	}
	call("/v1/chat/completions", `{"model":"mock-1"}`)
	stop()

	h.run("logs", "--endpoint", "greet", "--json")
	lines := strings.Split(strings.TrimSpace(h.out.String()), "\n")
	var row jsonRow
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &row) != nil || row.Endpoint != "greet" || len(row.Version) != 12 {
		t.Errorf("logs --endpoint:\n%s", h.out)
	}
	h.run("stats", "--by", "endpoint", "--json")
	var stats []statJSON
	if err := json.Unmarshal(h.out.Bytes(), &stats); err != nil || len(stats) != 2 {
		t.Fatalf("stats --by endpoint: %s", h.out)
	}
	for _, s := range stats {
		if (s.Group == "greet") != (s.Requests == 2) {
			t.Errorf("stats: %+v", stats)
		}
	}
}
