// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

func TestHTTPState(t *testing.T) {
	srv := newFake(t, &fake{era: mcp.EraModern})
	c := NewHTTP(HTTPOptions{URL: srv.URL})
	defer c.Close()
	if st := c.State(); st.Connected || st.Err != "" {
		t.Errorf("before the first call: %+v", st)
	}
	if _, err := c.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := c.State(); !st.Connected || st.Info.Era != mcp.EraModern {
		t.Errorf("connected: %+v", st)
	}
	dead := NewHTTP(HTTPOptions{URL: "http://127.0.0.1:1/mcp", Timeout: 2 * time.Second})
	_, _ = dead.Info(context.Background())
	if st := dead.State(); st.Connected || st.Err == "" {
		t.Errorf("unreachable: %+v", st)
	}
}

func TestStdioState(t *testing.T) {
	t.Parallel()
	s, _ := stdioServer(t, "legacy")
	if st := s.State(); st.Connected {
		t.Errorf("a lazy program doesn't run before its first call: %+v", st)
	}
	if _, err := s.Info(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := s.State(); !st.Connected || st.Info.Era != mcp.EraLegacy {
		t.Errorf("running: %+v", st)
	}
	_ = s.Close()
	if st := s.State(); st.Connected {
		t.Errorf("closed: %+v", st)
	}
}
