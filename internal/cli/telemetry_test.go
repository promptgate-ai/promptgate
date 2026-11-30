// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// TestTracesEndToEnd: with telemetry.otlp set, every request becomes a
// span with the GenAI attributes, sent to the collector when the
// gateway stops at the latest.
func TestTracesEndToEnd(t *testing.T) {
	var mu sync.Mutex
	var spans []map[string]any
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		zr, err := gzip.NewReader(r.Body)
		if err != nil || r.URL.Path != "/v1/traces" || r.Header.Get("Authorization") != "Bearer otel-token" {
			t.Errorf("collector got %s %v %v", r.URL.Path, err, r.Header)
			return
		}
		var doc struct {
			ResourceSpans []struct {
				ScopeSpans []struct {
					Spans []map[string]any `json:"spans"`
				} `json:"scopeSpans"`
			} `json:"resourceSpans"`
		}
		if err := json.NewDecoder(zr).Decode(&doc); err != nil {
			t.Error(err)
		}
		mu.Lock()
		for _, rs := range doc.ResourceSpans {
			for _, ss := range rs.ScopeSpans {
				spans = append(spans, ss.Spans...)
			}
		}
		mu.Unlock()
	}))
	defer collector.Close()
	h := newHarness(t, map[string]string{"OTLP_TOKEN": "otel-token"})
	addr, stop := gateway(t, h, "telemetry:\n  otlp:\n    endpoint: "+collector.URL+"\n    protocol: http/json\n"+
		"    headers: { Authorization: \"Bearer ${OTLP_TOKEN}\" }\n")
	req, _ := http.NewRequest("POST", "http://"+addr+"/v1/chat/completions",
		strings.NewReader(`{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer sk-client")
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	if res, err := http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	} else {
		res.Body.Close()
	}
	post(t, addr, `{"model":"groq:nope","messages":[{"role":"user","content":"hi"}]}`)
	if out := h.app.Out.(*syncBuffer).String(); !strings.Contains(out, "traces            "+collector.URL+" (http/json, 100% sampled)") {
		t.Errorf("banner:\n%s", out)
	}
	stop() // flushes the exporter
	mu.Lock()
	defer mu.Unlock()
	var server, client []map[string]any
	for _, s := range spans {
		if s["kind"] == 2.0 {
			server = append(server, s)
		} else {
			client = append(client, s)
		}
	}
	if len(server) != 2 || len(client) != 2 {
		t.Fatalf("spans: %v", spans)
	}
	attrs := func(s map[string]any) string { b, _ := json.Marshal(s["attributes"]); return string(b) }
	first := server[0]
	if first["name"] != "chat mock-1" || first["traceId"] != "4bf92f3577b34da6a3ce929d0e0e4736" || first["parentSpanId"] != "00f067aa0ba902b7" {
		t.Errorf("span: %v", first)
	}
	// The provider call is a client span below the request's.
	var below bool
	for _, c := range client {
		below = below || c["parentSpanId"] == first["spanId"] && c["traceId"] == first["traceId"] && c["kind"] == 3.0
	}
	if !below {
		t.Errorf("no client span below %v: %v", first["spanId"], client)
	}
	for _, want := range []string{`"key":"gen_ai.operation.name","value":{"stringValue":"chat"}`,
		`"key":"gen_ai.request.model","value":{"stringValue":"mock-1"}`, `"key":"gen_ai.provider.name","value":{"stringValue":"openai"}`,
		`"key":"gen_ai.usage.input_tokens"`, `"key":"http.response.status_code","value":{"intValue":"200"}`} {
		if !strings.Contains(attrs(first), want) {
			t.Errorf("missing %s in %s", want, attrs(first))
		}
	}
	if strings.Contains(attrs(first), "sk-client") || strings.Contains(attrs(spans[1]), "sk-client") {
		t.Error("a provider key in a span")
	}
}
