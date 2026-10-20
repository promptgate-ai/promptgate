// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
)

func TestCallerFromInsideTheProcess(t *testing.T) {
	f := newFixture(t, func(c *config.Config) { c.Auth.Mode = config.AuthKeys })
	var seen []event.Event
	c := &Caller{Key: &auth.Key{Name: "ui:admin"}, Observe: func(e event.Event) { seen = append(seen, e) }}
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	req = req.WithContext(WithCaller(req.Context(), c))
	rec := httptest.NewRecorder()
	f.gw.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("in-process: %d %s", rec.Code, rec.Body)
	}
	if len(seen) != 1 || seen[0].Key != "ui:admin" || f.lastEvent().Key != "ui:admin" {
		t.Errorf("both observers see the request as ui:admin: %v", seen)
	}
	if f.hits[len(f.hits)-1].auth != "Bearer sk-server-openai" {
		t.Errorf("the server-side provider key is used: %+v", f.hits[len(f.hits)-1])
	}
	// No client can be that caller: over the network the same request
	// has no credential.
	if res, _ := f.do("POST", "/v1/chat/completions", "", `{"model":"gpt-4o-mini"}`); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("over the network: %d", res.StatusCode)
	}
	// Without a key, the caller only observes; its credential decides.
	req = httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o-mini"}`))
	req = req.WithContext(WithCaller(req.Context(), &Caller{Observe: func(e event.Event) { seen = append(seen, e) }}))
	rec = httptest.NewRecorder()
	f.gw.Config.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || len(seen) != 2 || seen[1].Status != 401 {
		t.Errorf("observer-only caller: %d %d", rec.Code, len(seen))
	}
}
