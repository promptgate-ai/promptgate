// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func provider(base string) *catalog.Provider {
	return &catalog.Provider{Name: "up", BaseURL: base + "/v1", Timeout: 5 * time.Second,
		Headers: map[string]string{"Anthropic-Version": "2023-06-01", "X-Preset": "p"}}
}

func TestForwardRewritesHeadersAndAuth(t *testing.T) {
	var got *http.Request
	var body string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Connection", "X-Secret-Hop")
		w.Header().Set("X-Secret-Hop", "1")
		w.Header().Set("X-Request-Id", "req-1")
		w.WriteHeader(201)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer up.Close()

	in := httptest.NewRequest(http.MethodPost, "/v1/messages?beta=true", nil)
	in.Header.Set("Authorization", "Bearer client-secret")
	in.Header.Set("Cookie", "session=1")
	in.Header.Set("Accept-Encoding", "gzip")
	in.Header.Set("Anthropic-Version", "2024-01-01")
	in.Header.Set("Anthropic-Beta", "tools")
	in.Header.Set("X-Promptgate-Provider", "up")
	in.Header.Set("Connection", "X-Drop-Me")
	in.Header.Set("X-Drop-Me", "1")
	rec := httptest.NewRecorder()

	res, err := NewForwarder(NewPool()).Forward(rec, in, Target{
		Provider: provider(up.URL), Path: "/messages", RawQuery: "beta=true",
		Body: []byte(`{"model":"m"}`), APIKey: "server-key", Auth: catalog.AuthXAPIKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.URL.Path != "/v1/messages" || got.URL.RawQuery != "beta=true" || body != `{"model":"m"}` {
		t.Errorf("upstream saw %s?%s body=%s", got.URL.Path, got.URL.RawQuery, body)
	}
	checks := map[string]string{
		"X-Api-Key": "server-key", "Authorization": "", "Cookie": "", "Accept-Encoding": "",
		"Anthropic-Version": "2024-01-01", "Anthropic-Beta": "tools", "X-Preset": "p",
		"X-Promptgate-Provider": "", "X-Drop-Me": "",
	}
	for k, want := range checks {
		if v := got.Header.Get(k); v != want {
			t.Errorf("upstream header %s = %q, want %q", k, v, want)
		}
	}
	if rec.Code != 201 || rec.Body.String() != `{"ok":true}` || res.Status != 201 || res.Bytes != 11 {
		t.Errorf("client got %d %q, result %+v", rec.Code, rec.Body, res)
	}
	h := rec.Header()
	if h.Get(ProviderHeader) != "up" || h.Get("X-Request-Id") != "req-1" || h.Get("X-Secret-Hop") != "" {
		t.Errorf("response headers = %v", h)
	}
}

func TestBearerAndNoKey(t *testing.T) {
	var auth []string
	up := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Api-Key"))
	}))
	defer up.Close()
	f := NewForwarder(NewPool())
	for _, tc := range []Target{
		{Provider: provider(up.URL), Path: "/x", APIKey: "k1", Auth: catalog.AuthBearer},
		{Provider: provider(up.URL), Path: "/x", APIKey: "", Auth: catalog.AuthBearer},
		{Provider: provider(up.URL), Path: "/x", APIKey: "k3", Auth: catalog.AuthNone},
		// A Claude subscription token goes out as a bearer token even
		// where an API key would use x-api-key.
		{Provider: provider(up.URL), Path: "/x", APIKey: "sk-ant-oat01-t", Auth: catalog.AuthXAPIKey},
		{Provider: provider(up.URL), Path: "/x", APIKey: "sk-ant-api03-k", Auth: catalog.AuthXAPIKey},
	} {
		if _, err := f.Forward(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), tc); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Join(auth, ",") != "Bearer k1|,|,|,Bearer sk-ant-oat01-t|,|sk-ant-api03-k" {
		t.Errorf("auth headers = %v", auth)
	}
}

// TestStreamsWithoutBuffering proves the first event reaches the client
// while the upstream is still holding back the second one.
func TestStreamsWithoutBuffering(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "data: second\n\n")
	}))
	defer up.Close()
	defer close(release)

	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = NewForwarder(NewPool()).Forward(w, r, Target{Provider: provider(up.URL), Path: "/s"})
	}))
	defer gw.Close()

	res, err := http.Post(gw.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	line := make(chan string, 1)
	go func() {
		l, _ := bufio.NewReader(res.Body).ReadString('\n')
		line <- l
	}()
	select {
	case l := <-line:
		if l != "data: first\n" {
			t.Errorf("first line = %q", l)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first event was buffered instead of streamed")
	}
}

func TestUpstreamDownAndBadURL(t *testing.T) {
	up := httptest.NewServer(http.NotFoundHandler())
	base := up.URL
	up.Close()
	f := NewForwarder(NewPool())
	_, err := f.Forward(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: provider(base), Path: "/x"})
	if !errors.Is(err, ErrUpstream) {
		t.Errorf("err = %v, want ErrUpstream", err)
	}
	bad := &catalog.Provider{BaseURL: "http://[::1", Timeout: time.Second}
	if _, err := f.Forward(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: bad}); err == nil {
		t.Error("malformed base URL must fail")
	}
}

func TestNoRedirectFollowAndPoolReuse(t *testing.T) {
	up := httptest.NewServer(http.RedirectHandler("https://evil.example/", http.StatusFound))
	defer up.Close()
	pool := NewPool()
	rec := httptest.NewRecorder()
	if _, err := NewForwarder(pool).Forward(rec, httptest.NewRequest(http.MethodPost, "/", nil),
		Target{Provider: provider(up.URL), Path: "/x", APIKey: "k", Auth: catalog.AuthBearer}); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://evil.example/" {
		t.Errorf("redirect must be relayed, not followed: %d", rec.Code)
	}
	if pool.Client("http://a") != pool.Client("http://a") || pool.Client("http://a") == pool.Client("http://b") {
		t.Error("pool must share one client per origin")
	}
	pool.Close()
}

type failingWriter struct{ *httptest.ResponseRecorder }

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("client gone") }

func TestClientDisconnectStopsCopy(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("x", 1000))
	}))
	defer up.Close()
	_, err := NewForwarder(NewPool()).Forward(failingWriter{httptest.NewRecorder()},
		httptest.NewRequest(http.MethodPost, "/", nil), Target{Provider: provider(up.URL), Path: "/x"})
	if err == nil || errors.Is(err, ErrUpstream) {
		t.Errorf("err = %v, want client write error", err)
	}
}
