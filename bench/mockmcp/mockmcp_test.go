// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mockmcp

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// The real client talks to the mock: discovery, list and call.
func TestWithClient(t *testing.T) {
	srv := httptest.NewServer(New(3))
	defer srv.Close()
	c := upstream.NewHTTP(upstream.HTTPOptions{URL: srv.URL + "/s0"})
	defer c.Close()
	info, err := c.Info(context.Background())
	if err != nil || info.Version != "2026-07-28" {
		t.Fatalf("info = %+v %v", info, err)
	}
	list, err := c.Call(context.Background(), "tools/list", nil, upstream.CallOptions{})
	if err != nil || list.Error != nil || len(list.Result) < 100 {
		t.Fatalf("list = %+v %v", list, err)
	}
	res, err := c.Call(context.Background(), "tools/call", []byte(`{"name":"tool1","arguments":{"q":"x"}}`), upstream.CallOptions{})
	if err != nil || string(res.Result) != `{"resultType":"complete","content":[{"type":"text","text":"ok"}]}` {
		t.Fatalf("call = %+v %v", res, err)
	}
	if res, _ := c.Call(context.Background(), "prompts/list", nil, upstream.CallOptions{}); res.Error == nil {
		t.Error("unknown methods answer -32601")
	}
}
