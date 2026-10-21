// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"encoding/json/jsontext"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// fake is an MCP server in one of the shapes PromptGate meets in the
// field: modern, legacy with sessions, or legacy without them.
type fake struct {
	era       mcp.Era
	sessions  bool   // legacy: hand out and require Mcp-Session-Id
	version   string // legacy: version initialize answers with
	failInit  bool   // legacy: initialize fails
	reject    int    // modern: refuse this many calls as an unsupported version
	answered  []*mcp.Message
	mu        sync.Mutex
	live      map[string]bool
	n         int
	inits     int
	seen      []*http.Request
	params    []jsontext.Value
	cancelled []jsontext.Value
	deleted   []string
	answers   chan *mcp.Message // client responses to server requests
}

func newFake(t *testing.T, f *fake) *httptest.Server {
	f.live, f.answers = map[string]bool{}, make(chan *mcp.Message, 4)
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.seen = append(f.seen, r)
	f.mu.Unlock()
	if r.Method == http.MethodDelete {
		f.mu.Lock()
		f.deleted = append(f.deleted, r.Header.Get(mcp.HeaderSessionID))
		delete(f.live, r.Header.Get(mcp.HeaderSessionID))
		f.mu.Unlock()
		return
	}
	b, _ := io.ReadAll(r.Body)
	m, e := mcp.Decode(b)
	if e != nil {
		respond(w, 400, mcp.NewError(nil, e))
		return
	}
	if f.era == mcp.EraModern {
		f.modern(w, r, m)
		return
	}
	f.legacy(w, r, m)
}

func respond(w http.ResponseWriter, status int, m *mcp.Message) {
	b, _ := m.Encode()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (f *fake) modern(w http.ResponseWriter, r *http.Request, m *mcp.Message) {
	rm, e := mcp.ReadMeta(m.Params)
	if e == nil {
		e = rm.CheckModern()
	}
	if e == nil {
		e = mcp.CheckHeaders(r.Header, m, rm.ProtocolVersion)
	}
	if e != nil {
		respond(w, mcp.HTTPStatus(e.Code), mcp.NewError(m.ID, e))
		return
	}
	f.mu.Lock()
	refuse := f.reject > 0 && m.Method == mcp.MethodToolsCall
	if refuse {
		f.reject--
	}
	f.mu.Unlock()
	if refuse {
		respond(w, 400, mcp.NewError(m.ID, mcp.UnsupportedVersion(rm.ProtocolVersion, mcp.ModernVersions())))
		return
	}
	f.handle(w, r, m)
}

func (f *fake) legacy(w http.ResponseWriter, r *http.Request, m *mcp.Message) {
	f.mu.Lock()
	if m.Kind() == mcp.KindResult || m.Kind() == mcp.KindError {
		f.mu.Unlock()
		f.answers <- m
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if m.Method == mcp.MethodInitialize && f.failInit {
		f.mu.Unlock()
		respond(w, 400, mcp.NewError(m.ID, mcp.Errorf(-32000, "init refused")))
		return
	}
	if m.Method == mcp.MethodInitialize {
		f.inits++
		f.n++
		id := fmt.Sprintf("sess-%d", f.n)
		f.live[id] = true
		f.mu.Unlock()
		if f.sessions {
			w.Header().Set(mcp.HeaderSessionID, id)
		}
		res, _ := mcp.NewResult(m.ID, mcp.InitializeResult{ProtocolVersion: f.version,
			Capabilities: jsontext.Value(`{"tools":{}}`), ServerInfo: mcp.Implementation{Name: "old", Version: "1"}})
		respond(w, 200, res)
		return
	}
	sid := r.Header.Get(mcp.HeaderSessionID)
	known := f.live[sid]
	f.mu.Unlock()
	switch {
	case f.sessions && sid == "":
		respond(w, 400, mcp.NewError(nil, mcp.Errorf(-32000, "Bad Request: Server not initialized")))
	case f.sessions && !known:
		respond(w, 404, mcp.NewError(nil, mcp.Errorf(-32001, "Session not found")))
	case m.Method == mcp.MethodDiscover:
		respond(w, 200, mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
	case m.Kind() == mcp.KindNotification:
		if m.Method == mcp.MethodCancelled {
			f.mu.Lock()
			f.cancelled = append(f.cancelled, m.Params)
			f.mu.Unlock()
		}
		w.WriteHeader(http.StatusAccepted)
	default:
		f.handle(w, r, m)
	}
}

// handle serves the tools both eras share.
func (f *fake) handle(w http.ResponseWriter, r *http.Request, m *mcp.Message) {
	f.mu.Lock()
	f.params = append(f.params, m.Params)
	f.mu.Unlock()
	switch m.Method {
	case mcp.MethodDiscover:
		res, _ := mcp.NewResult(m.ID, jsontext.Value(`{"resultType":"complete","supportedVersions":["2026-07-28"],`+
			`"capabilities":{"tools":{}},"instructions":"be nice","_meta":{"io.modelcontextprotocol/serverInfo":{"name":"new","version":"2"}}}`))
		respond(w, 200, res)
		return
	case mcp.MethodToolsCall:
	default:
		respond(w, 404, mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
		return
	}
	p, _ := mcp.Call(m)
	switch p.Name {
	case "stream", "ask", "sample":
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		fmt.Fprint(w, ": keep-alive\n\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":1}}\n\n")
		fl.Flush()
		if method := map[string]string{"ask": "ping", "sample": "sampling/createMessage"}[p.Name]; method != "" {
			// A legacy server asking the client mid-call.
			fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":\"srv-1\",\"method\":%q}\n\n", method)
			fl.Flush()
			a := <-f.answers
			f.mu.Lock()
			f.answered = append(f.answered, a)
			f.mu.Unlock()
		}
		res, _ := mcp.NewResult(m.ID, jsontext.Value(`{"content":[{"type":"text","text":"done"}]}`))
		b, _ := res.Encode()
		fmt.Fprintf(w, "data: %s\n\n", b)
	case "hang":
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		<-r.Context().Done() // until the client gives up
	case "huge":
		res, _ := mcp.NewResult(m.ID, map[string]string{"text": strings.Repeat("x", 2<<20)})
		respond(w, 200, res)
	default:
		res, _ := mcp.NewResult(m.ID, jsontext.Value(`{"content":[{"type":"text","text":"hi"}]}`))
		respond(w, 200, res)
	}
}

func (f *fake) count() (requests, inits int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen), f.inits
}

func (f *fake) lastParams() jsontext.Value {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.params[len(f.params)-1]
}

func (f *fake) forget() {
	f.mu.Lock()
	f.live = map[string]bool{}
	f.mu.Unlock()
}
