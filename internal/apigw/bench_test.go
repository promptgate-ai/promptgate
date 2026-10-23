// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// benchGateway is a gateway in front of an upstream answering a small
// JSON document, with the given guardrails.
func benchGateway(b *testing.B, g config.Guardrails) (*Gateway, string) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":42,"title":"Fix the login page","state":"open","labels":["bug","ui"]}`)
	}))
	b.Cleanup(up.Close)
	cfg := config.Default()
	cfg.APIs = map[string]config.API{"bench": api(up.URL)}
	a := cfg.APIs["bench"]
	a.Headers.Set = map[string]string{"Authorization": "Bearer upstream", "X-Caller": "{{ key }}"}
	cfg.APIs["bench"] = a
	cfg.Guardrails = g
	plain, hash, _ := auth.Generate()
	cfg.Keys = []config.Key{{Name: "bench", Hash: hash}}
	snap, err := snapshot.Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		b.Fatal(err)
	}
	gw := New(Options{Snapshot: func() *snapshot.Snapshot { return snap }})
	b.Cleanup(gw.Close)
	return gw, plain
}

func benchCall(b *testing.B, g config.Guardrails) {
	gw, key := benchGateway(b, g)
	body := `{"title":"Fix the login page","body":"Users see a blank page after signing in."}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest("POST", "/api/bench/repos/acme/app/issues", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		gw.ServeHTTP(rec, req)
		if rec.Code != 200 {
			b.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
	}
}

// BenchmarkAPICall is one call through the gateway, upstream round trip
// on loopback included.
func BenchmarkAPICall(b *testing.B) { benchCall(b, config.Guardrails{}) }

// BenchmarkAPICallGuarded inspects the request and the answer.
func BenchmarkAPICallGuarded(b *testing.B) {
	benchCall(b, config.Guardrails{Rules: config.GuardRules{"secrets": {"action": "block"}, "pii": {"action": "mask"},
		"prompt_injection": {"action": "block", "roles": []any{"user", "tool"}}}})
}

// BenchmarkUpstreamDirect is the same request straight to the upstream:
// the baseline the gateway's cost is measured against.
func BenchmarkUpstreamDirect(b *testing.B) {
	gw, _ := benchGateway(b, config.Guardrails{})
	target := gw.opts.Snapshot().Config.APIs["bench"].URL + "/repos/acme/app/issues"
	client := &http.Client{}
	body := `{"title":"Fix the login page","body":"Users see a blank page after signing in."}`
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res, err := client.Post(target, "application/json", strings.NewReader(body))
		if err != nil {
			b.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}
}
