// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
)

// codeAccessDenied answers a call above the key's access level.
const codeAccessDenied = -32028

// toolClass is what calling one of srv's tools does: what the config's
// classify says, else what the tool's annotations say — read-only
// reads, not destructive writes, anything else deletes, as the spec
// assumes of a tool that says nothing.
func (g *Gateway) toolClass(ctx context.Context, rq *req, srv servers.Server, tool string) config.AccessClass {
	if c, ok := srv.Config.Classify[tool]; ok {
		return c
	}
	items, _, err := g.lists.get(ctx, srv, servers.Tools, rq.snap.Config.MCP.ListTTL.Std())
	if err != nil {
		return config.ClassDelete
	}
	for _, it := range items {
		if it.Name == tool {
			return classOf(it.Raw)
		}
	}
	return config.ClassDelete
}

// classOf reads a tool definition's annotations.
func classOf(def jsontext.Value) config.AccessClass {
	var a struct {
		ReadOnly    *bool `json:"readOnlyHint"`
		Destructive *bool `json:"destructiveHint"`
	}
	if ann := member(def, "annotations"); ann == nil || json.Unmarshal(ann, &a) != nil {
		return config.ClassDelete
	}
	switch {
	case a.ReadOnly != nil && *a.ReadOnly:
		return config.ClassRead
	case a.Destructive != nil && !*a.Destructive:
		return config.ClassWrite
	}
	return config.ClassDelete
}

// checkAccess refuses a call of a tool the key's access level doesn't
// cover; nil lets it through. It returns the tool's class when the key
// has a level or approvals to apply, "" otherwise.
func (g *Gateway) checkAccess(ctx context.Context, rq *req, c *call, srv servers.Server, tool, name string) (config.AccessClass, *mcp.Message) {
	level := rq.key.ToolLevel(srv.Name, tool)
	if level == config.AccessFull && rq.key.Approve == "" {
		return "", nil
	}
	class := g.toolClass(ctx, rq, srv, tool)
	if level.Permits(class) {
		return class, nil
	}
	c.status, c.guard = http.StatusForbidden, "access: blocked "+string(class)
	return class, fail(codeAccessDenied, "Access denied: %s %ss, and this key may only %s it (access: %s).",
		name, class, verb(level), level)
}

// visible reports whether a listed tool is within the key's level, so
// agents aren't offered tools they may not call.
func visible(rq *req, srv servers.Server, it servers.Item) bool {
	level := rq.key.ToolLevel(srv.Name, it.Name)
	if level == config.AccessFull {
		return true
	}
	class, ok := srv.Config.Classify[it.Name]
	if !ok {
		class = classOf(it.Raw)
	}
	return level.Permits(class)
}

func verb(l config.AccessLevel) string {
	if l == config.AccessRead {
		return "read"
	}
	return "read and write"
}
