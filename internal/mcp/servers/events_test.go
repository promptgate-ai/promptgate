// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/proxy"
)

func TestServerDownEvent(t *testing.T) {
	bus := ops.New()
	sub := bus.Subscribe("test", 4, nil)
	s := New(proxy.NewPool(), nil)
	defer s.Close()
	s.SetEvents(bus)
	s.Apply(mcpConfig(map[string]config.MCPServer{
		"dead": {URL: "http://127.0.0.1:1/mcp?token=secret", Timeout: config.Duration(2 * time.Second)},
	}))
	srv, _ := s.Get("dead")
	if _, err := srv.Conn.Info(context.Background()); err == nil {
		t.Fatal("reached a closed port")
	}
	select {
	case e := <-sub.Events():
		if e.Type != ops.MCPServerDown || e.Data["server"] != "dead" {
			t.Fatalf("event %+v", e)
		}
		if msg, _ := e.Data["error"].(string); msg == "" || strings.Contains(msg, "secret") {
			t.Fatalf("error = %q", msg)
		}
	case <-time.After(time.Second):
		t.Fatal("no mcp.server_down")
	}
}
