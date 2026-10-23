// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestControlToolsEndToEnd(t *testing.T) {
	type key struct{ plain, hash string }
	keys := map[string]key{}
	cfg := "keys:\n"
	for _, k := range []struct{ name, control string }{{"admin", "write"}, {"viewer", "read"}, {"agent", ""}} {
		plain, hash, err := auth.Generate()
		if err != nil {
			t.Fatal(err)
		}
		keys[k.name] = key{plain, hash}
		cfg += "  - name: " + k.name + "\n    hash: " + hash + "\n"
		if k.control != "" {
			cfg += "    control: " + k.control + "\n"
		}
	}
	h := newHarness(t, nil)
	addr, stop := gateway(t, h, cfg)
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()
	call := func(who, method, params string) string {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":{` + params + `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
		m, _ := mcp.Decode([]byte(body))
		req, _ := http.NewRequest("POST", "http://"+addr+"/mcp", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+keys[who].plain)
		hdr := http.Header{}
		mcp.SetHeaders(hdr, m, mcp.LatestModern)
		for k, v := range hdr {
			req.Header[k] = v
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if list := call("admin", "tools/list", ""); !strings.Contains(list, "promptgate__key_create") || !strings.Contains(list, "promptgate__stats") {
		t.Errorf("admin tools: %s", list)
	}
	if list := call("viewer", "tools/list", ""); strings.Contains(list, "promptgate__key_create") || !strings.Contains(list, "promptgate__stats") {
		t.Errorf("viewer tools: %s", list)
	}
	if list := call("agent", "tools/list", ""); strings.Contains(list, "promptgate__") {
		t.Errorf("a key without control sees none: %s", list)
	}
	if out := call("viewer", "tools/call", `"name":"promptgate__key_create","arguments":{"name":"x"},`); !strings.Contains(out, "Unknown tool") {
		t.Errorf("viewer writes: %s", out)
	}
	out := call("admin", "tools/call", `"name":"promptgate__key_create","arguments":{"name":"ci"},`)
	i := strings.Index(out, `pg_`)
	if i < 0 || strings.Contains(out, "isError") {
		t.Fatalf("key_create: %s", out)
	}
	ci := out[i : i+strings.IndexAny(out[i:], `\"`)]
	// The gateway uses the new key at once.
	keys["ci"] = key{plain: ci}
	if list := call("ci", "tools/list", ""); !strings.Contains(list, `"tools":[`) || strings.Contains(list, "Unauthorized") {
		t.Errorf("the new key works right away: %s", list)
	}
	if out := call("viewer", "tools/call", `"name":"promptgate__keys","arguments":{},`); !strings.Contains(out, `\"name\":\"ci\"`) {
		t.Errorf("keys: %s", out)
	}
	stop()
	stopped = true
	l, _ := h.app.load()
	path, _ := h.app.logPath(l.cfg)
	trail, err := h.app.openAudit(h.configPath(), path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer trail.Close()
	entries, _ := trail.Page(context.Background(), store.AuditFilter{}, 10)
	if len(entries) != 1 || entries[0].Actor != "mcp:admin" || entries[0].Action != "key.created" {
		t.Errorf("audit = %+v", entries)
	}
}
