// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"math"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

// codeRateLimited answers a request over limits.mcp. JSON-RPC leaves
// -32000 to -32099 to implementations; MCP itself uses a few of them.
const codeRateLimited = -32029

// admit takes a token of the tool's own limit and of the server's (or
// "*") before a request goes to a server — of both or of neither. The
// buckets count for everyone: they protect the server, not a share.
func (g *Gateway) admit(rq *req, c *call, server, tool string) *mcp.Message {
	ls := rq.snap.Limits.MCP
	var taken []ratelimit.Key
	now := time.Now()
	take := func(k ratelimit.Key, r ratelimit.Rule, what, text string) *mcp.Message {
		ok, wait := g.limiter.Take(k, r, now)
		if ok {
			taken = append(taken, k)
			return nil
		}
		for _, t := range taken {
			g.limiter.Refund(t)
		}
		secs := max(int(math.Ceil(wait.Seconds())), 1)
		c.status = http.StatusTooManyRequests
		return mcp.NewError(nil, mcp.Errorf(codeRateLimited, "rate limit exceeded for MCP %s (%s), retry in %ds", what, text, secs).
			WithData(map[string]int{"retryAfter": secs}))
	}
	if tool != "" {
		name := server + "/" + tool
		if r, ok := ls.Named(name); ok {
			if rej := take(ratelimit.Key{Scope: ratelimit.ScopeMCPTool, Name: name}, r.Rule, "tool "+name, r.Text); rej != nil {
				return rej
			}
		}
	}
	if r, ok := ls.For(server); ok {
		return take(ratelimit.Key{Scope: ratelimit.ScopeMCPServer, Name: server}, r.Rule, "server "+server, r.Text)
	}
	return nil
}
