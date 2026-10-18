// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// upper is a toy format converter: it upper-cases the body and answers
// with status, once the body is complete.
type upper struct {
	w      http.ResponseWriter
	status int
	buf    bytes.Buffer
	fail   error
}

func (u *upper) Write(p []byte) (int, error) { return u.buf.Write(p) }

func (u *upper) Close() error {
	u.w.Header().Set("Content-Type", "text/plain")
	u.w.WriteHeader(u.status)
	_, _ = io.WriteString(u.w, strings.ToUpper(u.buf.String()))
	return u.fail
}

func TestRewrite(t *testing.T) {
	var got http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "req-1")
		_, _ = io.WriteString(w, `hello`)
	}))
	t.Cleanup(up.Close)
	f := NewForwarder(NewPool())
	in := httptest.NewRequest(http.MethodPost, "/", nil)
	in.Header.Set("Anthropic-Version", "2023-06-01")
	in.Header.Set("X-Stainless-Lang", "js")
	in.Header.Set("User-Agent", "claude-cli")

	var conv *upper
	p := provider(up.URL)
	p.Headers = nil // only the client's vendor headers are under test
	rec := httptest.NewRecorder()
	res, err := f.Forward(rec, in, Target{Provider: p, APIKey: "g-key", Auth: catalog.AuthGoogKey,
		Rewrite: func(status int, h http.Header, w http.ResponseWriter) io.WriteCloser {
			if status != 200 || h.Get("Content-Type") != "application/json" {
				t.Errorf("rewrite got %d %v", status, h)
			}
			conv = &upper{w: w, status: http.StatusBadGateway}
			return conv
		}})
	if err != nil || res.Status != 502 || res.Bytes != 5 || rec.Code != 502 || rec.Body.String() != "HELLO" {
		t.Fatalf("res=%+v err=%v client=%d %q", res, err, rec.Code, rec.Body)
	}
	if rec.Header().Get("Content-Type") != "text/plain" || rec.Header().Get("X-Request-Id") != "req-1" ||
		rec.Header().Get(ProviderHeader) == "" {
		t.Errorf("client headers %v", rec.Header())
	}
	if got.Get("X-Goog-Api-Key") != "g-key" || got.Get("Anthropic-Version") != "" || got.Get("X-Stainless-Lang") != "" ||
		got.Get("User-Agent") != "claude-cli" {
		t.Errorf("upstream headers %v", got)
	}

	// A converter that never writes a status reports the provider's; its
	// Close error is returned.
	boom := errors.New("boom")
	rec = httptest.NewRecorder()
	res, err = f.Forward(rec, httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: provider(up.URL),
		Rewrite: func(int, http.Header, http.ResponseWriter) io.WriteCloser { return &silent{err: boom} }})
	if !errors.Is(err, boom) || res.Status != 200 || res.Bytes != 0 {
		t.Errorf("silent: %+v %v", res, err)
	}
}

type silent struct{ err error }

func (s *silent) Write(p []byte) (int, error) { return len(p), nil }
func (s *silent) Close() error                { return s.err }
