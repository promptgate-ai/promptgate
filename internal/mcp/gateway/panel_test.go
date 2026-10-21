// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestPanel(t *testing.T) {
	up := newUpstream(t, true)
	h := newHarness(t, map[string]config.MCPServer{
		"docs": {URL: up.URL},
		"off":  {URL: "https://off.example/mcp", Disabled: true},
		"cmd":  {Command: "node", Args: []string{"server.js"}},
	})
	st := h.gw.Status()
	if len(st) != 3 || st[0].Name != "cmd" || st[0].Transport != "stdio" || st[0].Target != "node server.js" || st[0].State.Connected ||
		st[1].Tools != -1 || st[1].State.Connected || !st[2].Disabled || st[2].Target != "https://off.example/mcp" {
		t.Fatalf("status = %+v", st)
	}
	tools, err := h.gw.ServerTools(context.Background(), "docs")
	if err != nil || len(tools) != 3 {
		t.Fatalf("tools = %v %v", tools, err)
	}
	if d := h.gw.Status()[1]; !d.State.Connected || d.State.Info.Era != mcp.EraLegacy || d.Tools != 3 {
		t.Errorf("after loading: %+v", d)
	}
	if err := h.gw.Restart("docs"); err != nil {
		t.Fatal(err)
	}
	if d := h.gw.Status()[1]; d.State.Connected || d.Tools != -1 {
		t.Errorf("after a restart: %+v", d)
	}
	if h.gw.Restart("off") == nil || h.gw.Restart("ghost") == nil {
		t.Error("only enabled servers restart")
	}
	if _, err := h.gw.ServerTools(context.Background(), "off"); err == nil {
		t.Error("a disabled server has no tools")
	}
}
