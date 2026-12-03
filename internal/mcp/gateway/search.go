// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"strings"
	"unicode"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
	"github.com/promptgate-ai/promptgate/internal/mcp/servers"
)

// Tool search: instead of every tool — ten servers are hundreds of
// definitions in every prompt — agents get two of PromptGate's own,
// promptgate<sep>find_tools and promptgate<sep>call_tool.
const (
	findTools    = "find_tools"
	callTool     = "call_tool"
	defaultFound = 8
	maxFound     = 25
)

// searching reports whether tools/list offers the search tools instead
// of the n tools the key may use.
func (g *Gateway) searching(rq *req, n int) bool {
	switch rq.snap.Config.MCP.ToolSearch {
	case config.ToolSearchOn:
		return true
	case config.ToolSearchAuto:
		return n > config.ToolSearchMin
	}
	return false
}

// searchTools are the two definitions agents get in search mode.
func searchTools(sep string) []jsontext.Value {
	find := `{"name":"` + config.MCPControl + sep + findTools + `","description":"Find the tools for a task among every tool ` +
		`this gateway offers. Returns their names, descriptions and input schemas; call one with ` + config.MCPControl + sep + callTool + `.",` +
		`"inputSchema":{"type":"object","properties":{"query":{"type":"string","description":"what the tool should do, in a few words"},` +
		`"limit":{"type":"integer","minimum":1,"maximum":25,"description":"how many tools to return; default 8"}},"required":["query"]},` +
		`"annotations":{"readOnlyHint":true}}`
	call := `{"name":"` + config.MCPControl + sep + callTool + `","description":"Call a tool found with ` + config.MCPControl + sep + findTools +
		` by its name, with the arguments its input schema asks for.",` +
		`"inputSchema":{"type":"object","properties":{"name":{"type":"string"},"arguments":{"type":"object"}},"required":["name"]}}`
	return []jsontext.Value{jsontext.Value(find), jsontext.Value(call)}
}

// findTools answers find_tools: the tools the key may use that match
// the query best, by their names and descriptions.
func (g *Gateway) findTools(ctx context.Context, rq *req, c *call, args jsontext.Value) *mcp.Message {
	var a struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	_ = json.Unmarshal(args, &a)
	if a.Limit < 1 {
		a.Limit = defaultFound
	}
	a.Limit = min(a.Limit, maxFound)
	items, _ := g.merged(ctx, rq, c, servers.Tools)
	terms := words(a.Query)
	type hit struct {
		name  string
		score int
		def   jsontext.Value
	}
	var hits []hit
	for _, it := range items {
		var d struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		}
		if json.Unmarshal(it, &d) != nil {
			continue
		}
		if s := score(terms, d.Name, d.Description); s > 0 || len(terms) == 0 {
			hits = append(hits, hit{d.Name, s, it})
		}
	}
	slices.SortStableFunc(hits, func(x, y hit) int {
		if x.score != y.score {
			return y.score - x.score
		}
		return strings.Compare(x.name, y.name)
	})
	hits = hits[:min(len(hits), a.Limit)]
	defs := make([]jsontext.Value, 0, len(hits))
	for _, h := range hits {
		defs = append(defs, h.def)
	}
	found, _ := json.Marshal(map[string]any{"tools": defs})
	text := string(found)
	if len(defs) == 0 {
		text = "No tool matches. Try other words."
	}
	return result(map[string]any{"content": []map[string]string{{"type": "text", "text": text}},
		"structuredContent": jsontext.Value(found)})
}

// callFound answers call_tool as a tools/call of the tool it names:
// through every check a direct call meets.
func (g *Gateway) callFound(ctx context.Context, rq *req, c *call, m *mcp.Message, args jsontext.Value) *mcp.Message {
	var a struct {
		Name      string         `json:"name"`
		Arguments jsontext.Value `json:"arguments"`
	}
	if json.Unmarshal(args, &a) != nil || a.Name == "" {
		return fail(mcp.CodeInvalidParams, "invalid params: %s needs the name of a tool", callTool)
	}
	sep := rq.snap.Config.MCP.Separator
	if a.Name == config.MCPControl+sep+findTools || a.Name == config.MCPControl+sep+callTool {
		return fail(mcp.CodeInvalidParams, "Unknown tool: %s", a.Name)
	}
	name, _ := json.Marshal(a.Name)
	params, err := jsonsniff.Set(m.Params, "name", name)
	if err == nil && a.Arguments != nil {
		params, err = jsonsniff.Set(params, "arguments", a.Arguments)
	} else if err == nil {
		params, err = jsonsniff.Remove(params, "arguments")
	}
	if err != nil {
		return fail(mcp.CodeInvalidParams, "invalid params: %v", err)
	}
	inner := *m
	inner.Params = params
	return g.callTool(ctx, rq, c, &inner)
}

// words splits text into lowercase words: letters and digits, the rest
// (separators, underscores, punctuation) between them.
func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// score ranks a tool for the query's terms: a whole word of the name
// counts most, part of the name less, the description least.
func score(terms []string, name, desc string) int {
	nameWords, descText := words(name), strings.ToLower(desc)
	lowName := strings.ToLower(name)
	s := 0
	for _, t := range terms {
		switch {
		case slices.Contains(nameWords, t):
			s += 4
		case strings.Contains(lowName, t):
			s += 2
		}
		if strings.Contains(descText, t) {
			s++
		}
	}
	return s
}
