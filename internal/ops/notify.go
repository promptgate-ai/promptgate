// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ops

import (
	"regexp"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/ratelimit"
)

// scopeNames names the rate limit scopes in limit.exceeded.
var scopeNames = map[ratelimit.Scope]string{
	ratelimit.ScopeKey: "key", ratelimit.ScopeModel: "model", ratelimit.ScopeProvider: "provider",
	ratelimit.ScopeUser: "user", ratelimit.ScopeEndpoint: "endpoint", ratelimit.ScopeMCPServer: "mcp_server",
	ratelimit.ScopeMCPTool: "mcp_tool", ratelimit.ScopeAPI: "api",
}

// LimitDenied returns the hook a rate limiter calls when it refuses a
// request; nil without a bus. An end user's bucket is reported by its
// key only: the id is sent in clear and must not leave the gateway.
func (b *Bus) LimitDenied() func(ratelimit.Key) {
	if b == nil {
		return nil
	}
	return func(k ratelimit.Key) {
		data := map[string]any{"scope": scopeNames[k.Scope]}
		if k.Scope == ratelimit.ScopeUser {
			data["key"], _, _ = strings.Cut(k.Name, "\x00")
		} else {
			data["name"] = k.Name
		}
		b.Throttle(LimitExceeded+"\x00"+string(rune('0'+k.Scope))+k.Name, throttleWindow, LimitExceeded, data)
	}
}

// ServerHealth returns the hook an MCP server's connection calls when
// it goes down or comes back; nil without a bus.
func (b *Bus) ServerHealth(server string) func(up bool, err error) {
	if b == nil {
		return nil
	}
	return func(up bool, err error) {
		if up {
			b.Publish(MCPServerUp, map[string]any{"server": server})
			return
		}
		data := map[string]any{"server": server}
		if err != nil {
			data["error"] = Scrub(err.Error())
		}
		b.Publish(MCPServerDown, data)
	}
}

var urlQuery = regexp.MustCompile(`(https?://[^\s"'?#]+)[?#][^\s"']*`)

// Scrub cuts query strings and fragments from the URLs in an error
// text, where tokens and keys tend to travel.
func Scrub(s string) string {
	if !strings.Contains(s, "://") {
		return s
	}
	return urlQuery.ReplaceAllString(s, "$1?…")
}
