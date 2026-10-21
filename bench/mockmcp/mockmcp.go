// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package mockmcp is a deterministic MCP server (protocol 2026-07-28,
// stateless) for benchmarks: server/discover, tools/list with a fixed
// number of tools and a tools/call that answers at once. Answers are
// built from pre-rendered bytes, so the mock costs microseconds.
package mockmcp

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Server answers MCP requests on any path.
type Server struct {
	tools []byte // the tools/list result
}

// New returns a server with n tools named tool0 … tool<n-1>.
func New(n int) *Server {
	var b strings.Builder
	b.WriteString(`{"resultType":"complete","tools":[`)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"name":"tool%d","description":"Benchmark tool %d.","inputSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`, i, i)
	}
	b.WriteString(`]}`)
	return &Server{tools: []byte(b.String())}
}

const (
	discover = `{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`
	called   = `{"resultType":"complete","content":[{"type":"text","text":"ok"}]}`
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
	}
	if json.Unmarshal(body, &m) != nil {
		http.Error(w, "not JSON-RPC", http.StatusBadRequest)
		return
	}
	if m.ID == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	var res []byte
	switch m.Method {
	case "server/discover":
		res = []byte(discover)
	case "tools/list":
		res = s.tools
	case "tools/call":
		res = []byte(called)
	default:
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}`, m.ID)
		return
	}
	var out bytes.Buffer
	out.Grow(len(res) + 48)
	out.WriteString(`{"jsonrpc":"2.0","id":`)
	out.Write(m.ID)
	out.WriteString(`,"result":`)
	out.Write(res)
	out.WriteByte('}')
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out.Bytes())
}
