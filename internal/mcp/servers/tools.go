// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package servers

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
)

// maxPages bounds a tools/list walk: a server handing out cursors
// forever must not keep PromptGate busy.
const maxPages = 100

// Tool is one tool as its server describes it.
type Tool struct {
	Name        string         // the server's own name for it
	Description string         // may be empty
	Raw         jsontext.Value // the whole definition, unchanged
}

// ListTools reads every page of a server's tools and keeps those its
// tools filter allows.
func ListTools(ctx context.Context, srv Server) ([]Tool, error) {
	var out []Tool
	cursor := ""
	seen := map[string]bool{}
	for range maxPages {
		params := jsontext.Value(`{}`)
		if cursor != "" {
			b, _ := json.Marshal(mcp.ListParams{Cursor: cursor})
			params = b
		}
		resp, err := srv.Conn.Call(ctx, mcp.MethodToolsList, params, upstream.CallOptions{})
		if err != nil {
			return nil, err
		}
		if resp.Kind() == mcp.KindError {
			return nil, fmt.Errorf("tools/list: %s", resp.Error.Message)
		}
		var page struct {
			Tools      []jsontext.Value `json:"tools"`
			NextCursor string           `json:"nextCursor"`
		}
		if err := json.Unmarshal(resp.Result, &page); err != nil {
			return nil, fmt.Errorf("tools/list: %w", err)
		}
		for _, raw := range page.Tools {
			var t struct {
				Name        string `json:"name"`
				Description string `json:"description"`
			}
			if json.Unmarshal(raw, &t) != nil || t.Name == "" || !srv.Config.Tools.Allowed(t.Name) {
				continue
			}
			out = append(out, Tool{Name: t.Name, Description: t.Description, Raw: raw})
		}
		if page.NextCursor == "" || seen[page.NextCursor] {
			return out, nil
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return out, errors.New("tools/list: more than 100 pages")
}

// Qualified is the name agents see: <server><sep><tool>.
func Qualified(server, tool, sep string) string { return server + sep + tool }

// Split reverses Qualified. Server names never contain the separator,
// so the first occurrence is the boundary.
func Split(name, sep string) (server, tool string, ok bool) {
	server, tool, ok = strings.Cut(name, sep)
	return server, tool, ok && server != "" && tool != ""
}
