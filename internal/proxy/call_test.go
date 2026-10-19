// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func TestCall(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/slow" {
			time.Sleep(200 * time.Millisecond)
		}
		w.WriteHeader(201)
		_, _ = io.WriteString(w, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+r.Header.Get("X-Goog-Api-Key")+" "+
			r.Header.Get("X-Extra")+" "+r.Header.Get("Content-Type")+" "+string(b))
	}))
	defer up.Close()
	f := NewForwarder(NewPool())
	p := &catalog.Provider{BaseURL: up.URL, Auth: catalog.AuthGoogKey, APIKey: "g-key", Headers: map[string]string{"X-Extra": "1"}}
	status, body, err := f.Call(context.Background(), p, "/models/x:generate", "alt=json", []byte(`{"a":1}`))
	if err != nil || status != 201 || string(body) != `POST /models/x:generate?alt=json g-key 1 application/json {"a":1}` {
		t.Errorf("%d %q %v", status, body, err)
	}
	p.Timeout = 20 * time.Millisecond
	if _, _, err := f.Call(context.Background(), p, "/slow", "", nil); !errors.Is(err, ErrUpstream) {
		t.Errorf("timeout: %v", err)
	}
	if _, _, err := f.Call(context.Background(), &catalog.Provider{BaseURL: "http://127.0.0.1:1"}, "/", "", nil); !errors.Is(err, ErrUpstream) {
		t.Errorf("unreachable: %v", err)
	}
	if _, _, err := f.Call(context.Background(), &catalog.Provider{BaseURL: "://bad"}, "", "", nil); err == nil {
		t.Error("bad URL must fail")
	}
}
