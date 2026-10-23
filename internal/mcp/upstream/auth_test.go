// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// rotating hands out t1, then t2 after a rejection.
type rotating struct {
	mu       sync.Mutex
	n        int
	rejected []string
	err      error
}

func (r *rotating) Authorization(context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return "", r.err
	}
	return []string{"Bearer t1", "Bearer t2"}[min(r.n, 1)], nil
}

func (r *rotating) Rejected(v string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rejected = append(r.rejected, v)
	r.n++
}

func TestOAuthAuthorizer(t *testing.T) {
	f := &fake{era: mcp.EraModern}
	inner := newFake(t, f)
	var mu sync.Mutex
	valid := "Bearer t1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := r.Header.Get("Authorization") == valid
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r.URL.Host, r.URL.Scheme, r.RequestURI = inner.Listener.Addr().String(), "http", ""
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		for k, v := range resp.Header {
			w.Header()[k] = v
		}
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 32<<10)
		n, _ := resp.Body.Read(buf)
		_, _ = w.Write(buf[:n])
	}))
	t.Cleanup(srv.Close)
	auth := &rotating{}
	c := NewHTTP(HTTPOptions{URL: srv.URL, Auth: auth})
	if m := call(t, c, "", fromLegacyClient); m.Kind() != mcp.KindResult {
		t.Fatalf("call = %+v", m)
	}
	// The server revokes t1: one 401, renewal, the call goes through.
	mu.Lock()
	valid = "Bearer t2"
	mu.Unlock()
	if m := call(t, c, "", fromLegacyClient); m.Kind() != mcp.KindResult {
		t.Fatalf("after revocation = %+v", m)
	}
	if len(auth.rejected) != 1 || auth.rejected[0] != "Bearer t1" {
		t.Errorf("rejected %v", auth.rejected)
	}
	// No token at all: an authorization error, nothing sent.
	auth.err = errors.New("not connected yet")
	if _, err := c.Call(context.Background(), mcp.MethodToolsCall, []byte(fromLegacyClient), CallOptions{}); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("no token: %v", err)
	}
}
