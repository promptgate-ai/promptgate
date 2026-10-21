// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// fromModernClient carries what a modern client sends; fromLegacyClient
// only a progress token.
const (
	fromModernClient = `{"name":"t","arguments":{"q":1},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"agent","version":"9"},"io.modelcontextprotocol/clientCapabilities":{"sampling":{}},` +
		`"io.modelcontextprotocol/logLevel":"debug","progressToken":"p1"}}`
	fromLegacyClient = `{"name":"t","arguments":{"q":1},"_meta":{"progressToken":"p1"}}`
)

func call(t *testing.T, c Conn, tool, params string) *mcp.Message {
	t.Helper()
	if params == "" {
		params = `{"name":"` + tool + `"}`
	}
	m, err := c.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(params), CallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestModernServer(t *testing.T) {
	f := &fake{era: mcp.EraModern}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL, Headers: http.Header{"Authorization": {"Bearer s3cret"}}})
	info, err := c.Info(context.Background())
	if err != nil || info.Era != mcp.EraModern || info.Version != "2026-07-28" || info.Server.Name != "new" || info.Instructions != "be nice" {
		t.Fatalf("info = %+v %v", info, err)
	}
	if m := call(t, c, "", fromLegacyClient); m.Kind() != mcp.KindResult {
		t.Fatalf("call = %+v", m)
	}
	// The server sees PromptGate's own metadata and the client's token.
	rm, _ := mcp.ReadMeta(f.lastParams())
	if rm.ClientInfo == nil || rm.ClientInfo.Name != "promptgate" || string(rm.ProgressToken) != `"p1"` {
		t.Errorf("meta upstream = %s", f.lastParams())
	}
	call(t, c, "", fromModernClient)
	if p := string(f.lastParams()); strings.Contains(p, "agent") || strings.Contains(p, "sampling") || strings.Contains(p, "logLevel") {
		t.Errorf("a client's identity and capabilities must not reach the server: %s", p)
	}
	if got := f.seen[len(f.seen)-1].Header.Get("Authorization"); got != "Bearer s3cret" {
		t.Errorf("configured headers must be sent, got %q", got)
	}
	if req, _ := f.count(); req != 3 {
		t.Errorf("one probe, two calls; got %d requests", req)
	}
}

func TestModernStreamAndParamHeaders(t *testing.T) {
	f := &fake{era: mcp.EraModern}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	var notes []string
	h := http.Header{"Mcp-Param-Region": {"eu"}}
	m, err := c.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"stream"}`),
		CallOptions{Headers: h, Notify: func(n *mcp.Message) { notes = append(notes, n.Method) }})
	if err != nil || m.Kind() != mcp.KindResult || len(notes) != 1 || notes[0] != mcp.MethodProgress {
		t.Fatalf("stream = %+v %v %v", m, err, notes)
	}
	if got := f.seen[len(f.seen)-1].Header.Get("Mcp-Param-Region"); got != "eu" {
		t.Errorf("Mcp-Param header = %q", got)
	}
	// A modern server's JSON-RPC errors come back as messages, not failures.
	m, err = c.Call(context.Background(), "nope/method", nil, CallOptions{})
	if err != nil || m.Kind() != mcp.KindError || m.Error.Code != mcp.CodeMethodNotFound {
		t.Errorf("unknown method = %+v %v", m, err)
	}
}

func TestLegacySession(t *testing.T) {
	f := &fake{era: mcp.EraLegacy, sessions: true, version: mcp.Version20250618}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	info, err := c.Info(context.Background())
	if err != nil || info.Era != mcp.EraLegacy || info.Version != mcp.Version20250618 || info.Server.Name != "old" {
		t.Fatalf("info = %+v %v", info, err)
	}
	call(t, c, "", fromModernClient)
	if p := string(f.lastParams()); strings.Contains(p, "protocolVersion") || !strings.Contains(p, `"progressToken":"p1"`) {
		t.Errorf("legacy servers get no modern metadata but the token: %s", p)
	}
	last := f.seen[len(f.seen)-1]
	if last.Header.Get(mcp.HeaderSessionID) != "sess-1" || last.Header.Get(mcp.HeaderProtocolVersion) != mcp.Version20250618 ||
		last.Header.Get(mcp.HeaderMethod) != "" {
		t.Errorf("legacy headers = %v", last.Header)
	}
	// The server restarts and forgets the session: set it up again once.
	f.forget()
	if m := call(t, c, "", ""); m.Kind() != mcp.KindResult {
		t.Fatalf("after expiry = %+v", m)
	}
	if _, inits := f.count(); inits != 2 {
		t.Errorf("initialize ran %d times, want 2", inits)
	}
	if err := c.Close(); err != nil || len(f.deleted) != 1 || f.deleted[0] != "sess-2" {
		t.Errorf("close = %v, deleted %v", err, f.deleted)
	}
}

func TestLegacyServerRequests(t *testing.T) {
	f := &fake{era: mcp.EraLegacy, sessions: true, version: mcp.Version20251125}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	call(t, c, "ask", "")
	call(t, c, "sample", "")
	if len(f.answered) != 2 || f.answered[0].Kind() != mcp.KindResult ||
		f.answered[1].Kind() != mcp.KindError || f.answered[1].Error.Code != mcp.CodeMethodNotFound {
		t.Errorf("ping must be answered, sampling refused: %+v", f.answered)
	}
}

func TestModernVersionChange(t *testing.T) {
	f := &fake{era: mcp.EraModern, reject: 1}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	if m := call(t, c, "", ""); m.Kind() != mcp.KindResult {
		t.Fatalf("after re-probe = %+v", m)
	}
	f.reject = 2 // twice in a row: the error reaches the caller
	if m := call(t, c, "", ""); m.Kind() != mcp.KindError || m.Error.Code != mcp.CodeUnsupportedProtocolVersion {
		t.Errorf("persistent refusal = %+v", m)
	}
}

func TestInitializeFailures(t *testing.T) {
	for name, f := range map[string]*fake{
		"refused":    {era: mcp.EraLegacy, failInit: true},
		"too old":    {era: mcp.EraLegacy, version: "2024-11-05"},
		"not legacy": {era: mcp.EraLegacy, version: mcp.Version20260728},
	} {
		if _, err := NewHTTP(HTTPOptions{URL: newFake(t, f).URL}).Info(context.Background()); err == nil {
			t.Errorf("%s: connected", name)
		}
	}
	c := NewHTTP(HTTPOptions{URL: newFake(t, &fake{era: mcp.EraModern}).URL})
	if _, err := c.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"_meta":1}`), CallOptions{}); err == nil {
		t.Error("a malformed _meta must not be sent")
	}
}

func TestStatelessLegacy(t *testing.T) {
	f := &fake{era: mcp.EraLegacy, version: mcp.Version20250326}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	info, err := c.Info(context.Background())
	if err != nil || info.Era != mcp.EraLegacy || info.Version != mcp.Version20250326 {
		t.Fatalf("info = %+v %v", info, err)
	}
	if m := call(t, c, "", ""); m.Kind() != mcp.KindResult {
		t.Fatalf("call = %+v", m)
	}
}

func TestOneConnectForConcurrentCalls(t *testing.T) {
	f := &fake{era: mcp.EraLegacy, sessions: true, version: mcp.Version20251125}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { call(t, c, "", "") })
	}
	wg.Wait()
	if _, inits := f.count(); inits != 1 {
		t.Errorf("initialize ran %d times for concurrent first calls", inits)
	}
}

func TestCancelLegacy(t *testing.T) {
	f := &fake{era: mcp.EraLegacy, sessions: true, version: mcp.Version20251125}
	srv := newFake(t, f)
	c := NewHTTP(HTTPOptions{URL: srv.URL, Timeout: 300 * time.Millisecond})
	_, err := c.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"hang"}`), CallOptions{})
	if err == nil {
		t.Fatal("a hanging call must time out")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		n := len(f.cancelled)
		f.mu.Unlock()
		if n == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("a legacy server must be told about the cancelled request")
}

func TestHTTPFailures(t *testing.T) {
	plain := func(status int, ctype, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", ctype)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	for name, c := range map[string]struct {
		url  string
		want error
	}{
		"unauthorized": {plain(401, "application/json", `{}`), ErrUnauthorized},
		"html":         {plain(200, "text/html", `<html>`), ErrProtocol},
		"no response":  {plain(200, "text/event-stream", "data: {\"jsonrpc\":\"2.0\",\"method\":\"n\"}\n\n"), ErrProtocol},
		"old only":     {plain(200, "application/json", `{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":["2099-01-01"]}}`), ErrNoVersion},
	} {
		_, err := NewHTTP(HTTPOptions{URL: c.url}).Info(context.Background())
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if _, err := NewHTTP(HTTPOptions{URL: plain(503, "text/plain", "down")}).Info(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "503") {
		t.Errorf("down: %v", err)
	}
	if _, err := NewHTTP(HTTPOptions{URL: "http://127.0.0.1:1"}).Info(context.Background()); err == nil {
		t.Error("unreachable must fail")
	}
}

func TestTooLarge(t *testing.T) {
	f := &fake{era: mcp.EraModern}
	c := NewHTTP(HTTPOptions{URL: newFake(t, f).URL, MaxBytes: 1 << 20})
	if _, err := c.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"huge"}`), CallOptions{}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge = %v", err)
	}
}
