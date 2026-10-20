// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// A surface mounts only its own route group, below its own prefix.
func TestRegisterMountsGroupBelowPrefix(t *testing.T) {
	snap, err := snapshot.Build(config.Default(), catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	e := New(func() *snapshot.Snapshot { return snap }, proxy.NewForwarder(proxy.NewPool()), nil)
	e.Register(mux, "/gw/", Routes{AgentProxyRoutes[0]})

	for _, tc := range []struct {
		path string
		want int
	}{
		{"/gw/v1/chat/completions", http.StatusUnauthorized}, // reached the pipeline
		{"/gw/v1/messages", http.StatusNotFound},             // not in the group
		{"/v1/chat/completions", http.StatusNotFound},        // not below the prefix
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(`{"model":"m"}`)))
		if rec.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.path, rec.Code, tc.want)
		}
	}
}
