// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// maxPages bounds a list walk: a server handing out cursors forever
// must not keep PromptGate busy.
const maxPages = 100

// Kind is one of the lists a server offers.
type Kind struct {
	Method     string // e.g. tools/list
	Field      string // the result member holding the items
	Key        string // the item member naming it
	Capability string // the server capability that offers the list
}

// The lists the gateway aggregates.
var (
	Tools             = Kind{mcp.MethodToolsList, "tools", "name", "tools"}
	Prompts           = Kind{mcp.MethodPromptsList, "prompts", "name", "prompts"}
	Resources         = Kind{mcp.MethodResourcesList, "resources", "uri", "resources"}
	ResourceTemplates = Kind{mcp.MethodResourceTemplatesList, "resourceTemplates", "uriTemplate", "resources"}
)

// Tool is one list item as its server describes it — a tool, prompt,
// resource or resource template.
type Tool struct {
	Name        string         // the server's own name for it (a URI for resources)
	Description string         // may be empty
	Raw         jsontext.Value // the whole definition, unchanged
}

// Item is the general name for a list entry.
type Item = Tool

// List reads every page of one of a server's lists. ttl is the
// shortest time the server allows the pages to be cached; 0 when it
// said nothing. Tools pass the server's tools filter.
func List(ctx context.Context, srv Server, k Kind) (items []Item, ttl time.Duration, err error) {
	cursor := ""
	seen := map[string]bool{}
	ttl = -1
	for range maxPages {
		params := jsontext.Value(`{}`)
		if cursor != "" {
			b, _ := json.Marshal(mcp.ListParams{Cursor: cursor})
			params = b
		}
		resp, err := srv.Conn.Call(ctx, k.Method, params, upstream.CallOptions{})
		if err != nil {
			return nil, 0, err
		}
		if resp.Kind() == mcp.KindError {
			return nil, 0, fmt.Errorf("%s: %s", k.Method, resp.Error.Message)
		}
		var page map[string]jsontext.Value
		var info mcp.ListInfo
		if err := json.Unmarshal(resp.Result, &page); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", k.Method, err)
		}
		if err := json.Unmarshal(resp.Result, &info); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", k.Method, err)
		}
		if info.TTLMs != nil && (ttl < 0 || time.Duration(*info.TTLMs)*time.Millisecond < ttl) {
			ttl = max(time.Duration(*info.TTLMs)*time.Millisecond, 0)
		}
		var raws []jsontext.Value
		if v, ok := page[k.Field]; ok {
			if err := json.Unmarshal(v, &raws); err != nil {
				return nil, 0, fmt.Errorf("%s: %s: %w", k.Method, k.Field, err)
			}
		}
		for _, raw := range raws {
			var fields map[string]jsontext.Value
			if json.Unmarshal(raw, &fields) != nil {
				continue
			}
			var name, desc string
			if json.Unmarshal(fields[k.Key], &name) != nil || name == "" {
				continue
			}
			_ = json.Unmarshal(fields["description"], &desc)
			if k == Tools && !srv.Config.Tools.Allowed(name) {
				continue
			}
			items = append(items, Item{Name: name, Description: desc, Raw: raw})
		}
		if info.NextCursor == "" || seen[info.NextCursor] {
			return items, max(ttl, 0), nil
		}
		seen[info.NextCursor] = true
		cursor = info.NextCursor
	}
	return items, max(ttl, 0), fmt.Errorf("%s: more than %d pages", k.Method, maxPages)
}

// ListTools reads every page of a server's tools and keeps those its
// tools filter allows.
func ListTools(ctx context.Context, srv Server) ([]Tool, error) {
	tools, _, err := List(ctx, srv, Tools)
	return tools, err
}

// Qualified is the name agents see: <server><sep><tool>.
func Qualified(server, tool, sep string) string { return server + sep + tool }

// Split reverses Qualified. Server names never contain the separator,
// so the first occurrence is the boundary.
func Split(name, sep string) (server, tool string, ok bool) {
	server, tool, ok = strings.Cut(name, sep)
	return server, tool, ok && server != "" && tool != ""
}
