// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package connect

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// fakeGateway speaks just enough of the gateway's transport.
type fakeGateway struct {
	mu       sync.Mutex
	sessions map[string]bool
	n        int
	deleted  []string
	headers  []http.Header
}

func (g *fakeGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer pg_ok" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","error":{"code":-32600,"message":"Unauthorized"}}`))
		return
	}
	if r.Method == http.MethodDelete {
		g.deleted = append(g.deleted, r.Header.Get(mcp.HeaderSessionID))
		return
	}
	b, _ := io.ReadAll(r.Body)
	m, _ := mcp.Decode(b)
	g.headers = append(g.headers, r.Header.Clone())
	reply := func(res string) {
		out, _ := mcp.NewResult(m.ID, []byte(res))
		enc, _ := out.Encode()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(enc)
	}
	if rm, _ := mcp.ReadMeta(m.Params); rm.ProtocolVersion != "" {
		reply(`{"modern":true}`) // a stateless modern request
		return
	}
	switch {
	case m.Method == mcp.MethodInitialize:
		g.n++
		id := fmt.Sprint("s", g.n)
		g.sessions[id] = true
		w.Header().Set(mcp.HeaderSessionID, id)
		reply(`{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"fake","version":"1"}}`)
	case m.Kind() == mcp.KindNotification:
		w.WriteHeader(http.StatusAccepted)
	case !g.sessions[r.Header.Get(mcp.HeaderSessionID)]:
		http.Error(w, "session not found", http.StatusNotFound)
	case m.Method == "stream":
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\n")
		fmt.Fprint(w, "data: \"params\":{\"progressToken\":1,\"progress\":1}}\n\n")
		fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"done\":true}}\n\n", m.ID)
	default:
		reply(`{"session":"` + r.Header.Get(mcp.HeaderSessionID) + `","version":"` + r.Header.Get(mcp.HeaderProtocolVersion) + `"}`)
	}
}

func run(t *testing.T, g http.Handler, key, input string) string {
	t.Helper()
	srv := httptest.NewServer(g)
	defer srv.Close()
	var out bytes.Buffer
	if err := Run(context.Background(), Options{URL: srv.URL, Key: key, In: strings.NewReader(input), Out: &out}); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

const initLine = `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}` + "\n"

func TestLegacySession(t *testing.T) {
	g := &fakeGateway{sessions: map[string]bool{}}
	out := run(t, g, "pg_ok", initLine+`{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n\n"+
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"+`{"jsonrpc":"2.0","id":2,"method":"stream"}`+"\n")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("lines:\n%s", out)
	}
	if !strings.Contains(out, `"session":"s1","version":"2025-06-18"`) {
		t.Errorf("the session and version go with every request:\n%s", out)
	}
	if !strings.Contains(out, `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":1,"progress":1}}`) ||
		!strings.Contains(out, `"id":2,"result":{"done":true}`) {
		t.Errorf("streamed messages arrive one per line:\n%s", out)
	}
	if len(g.deleted) != 1 || g.deleted[0] != "s1" {
		t.Errorf("the session ends with stdin: %v", g.deleted)
	}
}

func TestReopensForgottenSession(t *testing.T) {
	g := &fakeGateway{sessions: map[string]bool{}}
	srv := httptest.NewServer(g)
	defer srv.Close()
	r, w := io.Pipe()
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- Run(context.Background(), Options{URL: srv.URL, Key: "pg_ok", In: r, Out: &out}) }()
	_, _ = io.WriteString(w, initLine)
	waitFor(t, func() bool { return strings.Contains(out.String(), "serverInfo") })
	g.mu.Lock()
	g.sessions = map[string]bool{} // the gateway restarted
	g.mu.Unlock()
	_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":5,"method":"tools/list"}`+"\n")
	_ = w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":5,"result":{"session":"s2"`) || strings.Count(out.String(), "serverInfo") != 1 {
		t.Errorf("a new session, transparently:\n%s", out.String())
	}
}

func TestModernAndErrors(t *testing.T) {
	g := &fakeGateway{sessions: map[string]bool{}}
	modern := `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"x","_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}` + "\n"
	out := run(t, g, "pg_ok", modern)
	if h := g.headers[0]; !strings.Contains(out, `"modern":true`) || h.Get(mcp.HeaderMethod) != "tools/call" || h.Get(mcp.HeaderName) != "x" ||
		h.Get(mcp.HeaderProtocolVersion) != "2026-07-28" {
		t.Errorf("modern headers: %v\n%s", h, out)
	}
	out = run(t, g, "pg_wrong", `{"jsonrpc":"2.0","id":4,"method":"ping"}`+"\n"+`{"jsonrpc":"2.0","method":"notifications/x"}`+"\n")
	if strings.TrimSpace(out) != `{"jsonrpc":"2.0","id":4,"error":{"code":-32600,"message":"Unauthorized"}}` {
		t.Errorf("a 401 answers the request with its id:\n%s", out)
	}
	out = run(t, g, "pg_ok", "not json\n")
	if !strings.Contains(out, `"code":-32700`) {
		t.Errorf("parse error: %s", out)
	}
	var buf bytes.Buffer
	_ = Run(context.Background(), Options{URL: "http://127.0.0.1:1/mcp", Key: "k", In: strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"ping"}` + "\n"), Out: &buf})
	if !strings.Contains(buf.String(), `"id":9`) || !strings.Contains(buf.String(), "not reachable") {
		t.Errorf("unreachable: %s", buf.String())
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 500 && !cond(); i++ {
		<-time.After(10 * time.Millisecond)
	}
	if !cond() {
		t.Fatal("timed out")
	}
}
