// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// upstreamServer is a fake MCP server behind the gateway: modern, or
// legacy with an initialize session.
type upstreamServer struct {
	URL    string
	legacy bool
	tools  string // the tools/list items
	extra  string // more tools/list result members, e.g. `,"ttlMs":1000`

	mu        sync.Mutex
	lists     int               // tools/list calls
	last      map[string]string // method → raw params last received
	headers   http.Header       // of the last tools/call
	cancelled int
}

func newUpstream(t *testing.T, legacy bool) *upstreamServer {
	t.Helper()
	u := &upstreamServer{legacy: legacy, last: map[string]string{},
		tools: `{"name":"search","description":"Search","inputSchema":{"type":"object"}},` +
			`{"name":"hang","inputSchema":{"type":"object"}},{"name":"delete_all","inputSchema":{"type":"object"}}`}
	srv := httptest.NewServer(http.HandlerFunc(u.serve))
	t.Cleanup(srv.Close)
	u.URL = srv.URL
	return u
}

func (u *upstreamServer) seen(method string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.last[method]
}

func (u *upstreamServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		return
	}
	b, _ := io.ReadAll(r.Body)
	m, e := mcp.Decode(b)
	if e != nil {
		http.Error(w, "bad", 400)
		return
	}
	u.mu.Lock()
	u.last[m.Method] = string(m.Params)
	switch m.Method {
	case mcp.MethodToolsList:
		u.lists++
	case mcp.MethodToolsCall:
		u.headers = r.Header.Clone()
	case mcp.MethodCancelled:
		u.cancelled++
	}
	tools, extra := u.tools, u.extra
	u.mu.Unlock()
	if m.Kind() == mcp.KindNotification {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	caps := `{"tools":{},"prompts":{},"resources":{}}`
	var res string
	switch m.Method {
	case mcp.MethodDiscover:
		if u.legacy {
			u.reply(w, mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
			return
		}
		res = `{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":` + caps + `}`
	case mcp.MethodInitialize:
		w.Header().Set(mcp.HeaderSessionID, "up-1")
		res = `{"protocolVersion":"2025-06-18","capabilities":` + caps + `,"serverInfo":{"name":"fake","version":"1"}}`
	case mcp.MethodToolsList:
		res = `{"tools":[` + tools + `]` + extra + `}`
	case mcp.MethodToolsCall:
		var p struct {
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
			Meta      map[string]any `json:"_meta"`
		}
		_ = json.Unmarshal(m.Params, &p)
		switch {
		case p.Name == "echo": // the arguments as the server got them
			text, _ := json.Marshal(string(p.Arguments))
			u.reply(w, mustResult(m.ID, `{"content":[{"type":"text","text":`+string(text)+`}]}`))
			return
		case p.Name == "leak":
			u.reply(w, mustResult(m.ID, `{"content":[{"type":"text","text":"falcon plans, write to jane.doe@example.org"},`+
				`{"type":"image","data":"ZmFsY29u","mimeType":"image/png"}],"structuredContent":{"note":"falcon"}}`))
			return
		case p.Name == "hang":
			<-r.Context().Done()
			return
		case p.Meta["progressToken"] != nil && strings.Contains(r.Header.Get("Accept"), "text/event-stream"):
			tok, _ := json.Marshal(p.Meta["progressToken"])
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":%s,\"progress\":1,\"total\":2}}\n\n", tok)
			out, _ := mustResult(m.ID, `{"content":[{"type":"text","text":"done"}]}`).Encode()
			fmt.Fprintf(w, "event: message\ndata: %s\n\n", out)
			return
		}
		res = `{"content":[{"type":"text","text":"called ` + p.Name + `"}],"isError":` + fmt.Sprint(p.Name == "fails") + `}`
	case mcp.MethodPromptsList:
		res = `{"prompts":[{"name":"summary","description":"Summarize"}]}`
	case mcp.MethodPromptsGet:
		res = `{"messages":[{"role":"user","content":{"type":"text","text":"prompt"}}]}`
	case mcp.MethodResourcesList:
		res = `{"resources":[{"uri":"docs://readme","name":"readme"}]}`
	case mcp.MethodResourceTemplatesList:
		res = `{"resourceTemplates":[{"uriTemplate":"docs://pages/{id}","name":"page"}]}`
	case mcp.MethodResourcesRead:
		res = `{"contents":[{"uri":"docs://readme","text":"hello"}]}`
	default:
		u.reply(w, mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
		return
	}
	u.reply(w, mustResult(m.ID, res))
}

func (u *upstreamServer) reply(w http.ResponseWriter, m *mcp.Message) {
	out, _ := m.Encode()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func mustResult(id jsontext.Value, res string) *mcp.Message {
	m, _ := mcp.NewResult(id, jsontext.Value(res))
	return m
}
