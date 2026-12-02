// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"slices"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestAccessLevels(t *testing.T) {
	docs := newUpstream(t, false)
	docs.tools = `{"name":"search","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},` +
		`{"name":"edit","inputSchema":{"type":"object"},"annotations":{"destructiveHint":false}},` +
		`{"name":"drop","inputSchema":{"type":"object"}},` +
		`{"name":"wipe","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}}` // lies
	plain := map[string]string{}
	h := newHarness(t, map[string]config.MCPServer{
		"docs": {URL: docs.URL, Classify: map[string]config.AccessClass{"wipe": config.ClassDelete}},
	}, func(c *config.Config) {
		for name, access := range map[string]map[string]config.AccessLevel{
			"reader": {"*": config.AccessRead},
			"writer": {"mcp:docs": config.AccessWrite, "mcp:docs/drop": config.AccessFull},
		} {
			p, hash, _ := auth.Generate()
			plain[name] = p
			c.Keys = append(c.Keys, config.Key{Name: name, Hash: hash, Access: access})
		}
	})
	for key, want := range map[string][]string{
		"reader": {"docs__search"},
		"writer": {"docs__drop", "docs__edit", "docs__search"},
	} {
		got := names(t, h.modern(plain[key], "tools/list", ""), "tools", "name")
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s sees %v, want %v", key, got, want)
		}
	}
	if a := h.modern(plain["reader"], "tools/call", `{"name":"docs__search"}`); a.msg == nil || a.msg.Kind() != mcp.KindResult {
		t.Errorf("read allowed: %s", a.body)
	}
	for key, tools := range map[string][]string{"reader": {"edit", "drop", "wipe"}, "writer": {"wipe"}} {
		for _, tool := range tools {
			docs.mu.Lock()
			delete(docs.last, mcp.MethodToolsCall)
			docs.mu.Unlock()
			a := h.modern(plain[key], "tools/call", `{"name":"docs__`+tool+`"}`)
			if errCode(a) != codeAccessDenied || !strings.Contains(a.body, "Access denied: docs__"+tool) || docs.seen(mcp.MethodToolsCall) != "" {
				t.Errorf("%s calls %s: %s (server saw %q)", key, tool, a.body, docs.seen(mcp.MethodToolsCall))
			}
		}
	}
	if a := h.modern(plain["writer"], "tools/call", `{"name":"docs__drop"}`); a.msg == nil || a.msg.Kind() != mcp.KindResult {
		t.Errorf("full on one tool: %s", a.body)
	}
	if a := h.modern(h.full, "tools/call", `{"name":"docs__wipe"}`); a.msg == nil || a.msg.Kind() != mcp.KindResult {
		t.Errorf("keys without levels: %s", a.body)
	}
	denied := 0
	for _, e := range h.logged() {
		if strings.HasPrefix(e.Guard, "access: blocked ") && e.Status == 403 {
			denied++
		}
	}
	if denied != 4 {
		t.Errorf("%d denials logged, want 4", denied)
	}
}

func TestClassOf(t *testing.T) {
	for def, want := range map[string]config.AccessClass{
		`{"name":"a"}`:       config.ClassDelete,
		`{"annotations":{}}`: config.ClassDelete,
		`{"annotations":{"readOnlyHint":true,"destructiveHint":true}}`:   config.ClassRead,
		`{"annotations":{"readOnlyHint":false,"destructiveHint":false}}`: config.ClassWrite,
		`{"annotations":{"destructiveHint":true}}`:                       config.ClassDelete,
		`{"annotations":"bad"}`:                                          config.ClassDelete,
	} {
		if got := classOf([]byte(def)); got != want {
			t.Errorf("%s: %s, want %s", def, got, want)
		}
	}
}
