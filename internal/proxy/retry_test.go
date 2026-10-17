// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRetryableStatusWritesNothing(t *testing.T) {
	status := http.StatusServiceUnavailable
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"error":"overloaded"}`)
	}))
	t.Cleanup(up.Close)
	f := NewForwarder(NewPool())
	retry := func(code int) bool { return code >= 500 }

	rec := httptest.NewRecorder()
	res, err := f.Forward(rec, httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: provider(up.URL), Retry: retry})
	if !errors.Is(err, ErrRetryable) || res.Status != 503 || res.Bytes != 0 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if rec.Body.Len() != 0 || rec.Header().Get(ProviderHeader) != "" || rec.Code != 200 /* recorder default: untouched */ {
		t.Errorf("client saw %d %q %v", rec.Code, rec.Body, rec.Header())
	}

	// A status Retry declines passes through as usual.
	status = http.StatusBadRequest
	rec = httptest.NewRecorder()
	res, err = f.Forward(rec, httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: provider(up.URL), Retry: retry})
	if err != nil || res.Status != 400 || rec.Code != 400 || rec.Body.String() != `{"error":"overloaded"}` {
		t.Errorf("pass-through: %+v %v %d %q", res, err, rec.Code, rec.Body)
	}
}
