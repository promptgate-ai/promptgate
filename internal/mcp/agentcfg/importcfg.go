// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package agentcfg moves MCP setups between coding agents and
// PromptGate: it reads the MCP servers out of Claude Code, Claude
// Desktop, Cursor and VS Code configs — secrets replaced by ${ENV}
// references — and writes the entries that point an agent at the
// gateway.
package agentcfg

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Imported is one server found in an agent's config.
type Imported struct {
	Name   string // as PromptGate will call it
	From   string // its name in the agent's config
	Source string // the file it came from
	Server config.MCPServer
	// Env names the variables PromptGate's environment must provide:
	// secrets moved out of the config.
	Env []string
	// Skip says why the server can't be imported; Server is empty then.
	Skip string
	// Notes are what the operator should look at.
	Notes []string
}

// entry is a server as the agents write it. Claude Code, Claude
// Desktop and Cursor use the same shape; VS Code adds "type".
type entry struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	Cwd     string            `json:"cwd"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// Parse reads the servers of one agent config: the top-level
// "mcpServers" (or VS Code's "servers") and, in ~/.claude.json, those of
// every project. self reports a server that is PromptGate itself, which
// is left out.
func Parse(raw []byte, source string, self func(entry Entry) bool) ([]Imported, error) {
	var doc struct {
		MCPServers map[string]jsontext.Value `json:"mcpServers"`
		Servers    map[string]jsontext.Value `json:"servers"`
		Projects   map[string]struct {
			MCPServers map[string]jsontext.Value `json:"mcpServers"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(raw, &doc, json.RejectUnknownMembers(false)); err != nil {
		return nil, fmt.Errorf("%s: %w", source, err)
	}
	all := map[string]jsontext.Value{}
	for _, m := range []map[string]jsontext.Value{doc.MCPServers, doc.Servers} {
		for n, v := range m {
			all[n] = v
		}
	}
	paths := make([]string, 0, len(doc.Projects))
	for p := range doc.Projects {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		for n, v := range doc.Projects[p].MCPServers {
			if _, ok := all[n]; !ok {
				all[n] = v
			}
		}
	}
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]Imported, 0, len(names))
	for _, n := range names {
		var e entry
		if err := json.Unmarshal(all[n], &e, json.RejectUnknownMembers(false)); err != nil {
			out = append(out, Imported{Name: n, From: n, Source: source, Skip: "not a server entry: " + err.Error()})
			continue
		}
		out = append(out, convert(n, source, e, self))
	}
	return out, nil
}

// Entry is the part of a server entry that tells whether it is
// PromptGate itself.
type Entry struct {
	URL     string
	Command string
	Args    []string
}

func convert(name, source string, e entry, self func(Entry) bool) Imported {
	im := Imported{Name: ServerName(name), From: name, Source: source}
	if self != nil && self(Entry{e.URL, e.Command, e.Args}) {
		im.Skip = "this is PromptGate itself"
		return im
	}
	switch {
	case e.Type == "sse":
		im.Skip = "uses the deprecated HTTP+SSE transport, which PromptGate doesn't speak"
		return im
	case e.URL != "":
		im.Server.URL = im.secretURL(e.URL)
		for k, v := range e.Headers {
			if im.Server.Headers == nil {
				im.Server.Headers = map[string]string{}
			}
			im.Server.Headers[k] = im.secretHeader(k, v)
		}
		if !hasAuthorization(e.Headers) && len(im.Env) == 0 {
			// No credentials of its own: agents sign in to such servers with
			// OAuth themselves; PromptGate does it from now on, when the
			// server asks.
			im.Server.OAuth = config.OAuthAuto
			im.Notes = append(im.Notes, "OAuth when the server asks for it: promptgate oauth connect "+config.MCPConnection(im.Name))
		}
	case e.Command != "":
		im.Server.Command, im.Server.Dir = e.Command, e.Cwd
		im.Server.Args = im.secretArgs(e.Args)
		for k, v := range e.Env {
			if im.Server.Env == nil {
				im.Server.Env = map[string]string{}
			}
			im.Server.Env[k] = im.secretEnv(k, v)
		}
	default:
		im.Skip = "has neither url nor command"
	}
	sort.Strings(im.Env)
	return im
}

var (
	nameChars  = regexp.MustCompile(`[^a-z0-9-]+`)
	secretWord = regexp.MustCompile(`(?i)(key|token|secret|passw|pwd|auth|credential|cookie|session|bearer|pat$)`)
	envRef     = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}$`)
)

// ServerName makes name a valid PromptGate server name: lowercase
// letters, digits and '-', at most 32, not a reserved one.
func ServerName(name string) string {
	n := strings.Trim(nameChars.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if len(n) > 32 {
		n = strings.TrimRight(n[:32], "-")
	}
	if n == "" {
		n = "server"
	}
	if n == config.MCPEndpoints || n == config.MCPControl {
		n += "-mcp"
	}
	return n
}

// varName is the environment variable a secret of this server moves to.
func (im *Imported) varName(part string) string {
	v := strings.ToUpper(nameChars.ReplaceAllString(strings.ToLower(im.Name+"_"+part), "_"))
	return strings.ReplaceAll(strings.Trim(v, "_"), "-", "_")
}

// moved records a secret moved to variable v and returns its reference.
func (im *Imported) moved(v string) string {
	for _, e := range im.Env {
		if e == v {
			return "${" + v + "}"
		}
	}
	im.Env = append(im.Env, v)
	return "${" + v + "}"
}

func (im *Imported) secretEnv(k, v string) string {
	if envRef.MatchString(v) || !secretWord.MatchString(k) {
		return v
	}
	return im.moved(strings.ToUpper(k))
}

func (im *Imported) secretHeader(k, v string) string {
	if envRef.MatchString(strings.TrimPrefix(v, "Bearer ")) || !secretWord.MatchString(k) && !strings.HasPrefix(v, "Bearer ") {
		return v
	}
	if rest, ok := strings.CutPrefix(v, "Bearer "); ok && rest != "" {
		return "Bearer " + im.moved(im.varName("token"))
	}
	return im.moved(im.varName(k))
}

func (im *Imported) secretURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	changed := false
	for k := range q {
		if secretWord.MatchString(k) && !envRef.MatchString(q.Get(k)) {
			q.Set(k, "SECRET_"+k)
			changed = true
		}
	}
	if u.User != nil {
		u.User = nil
		im.Notes = append(im.Notes, "the URL's user and password were left out — send them as a header instead")
	}
	if !changed {
		return u.String()
	}
	// Build the query by hand: url.Values would escape ${…}.
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		v := q.Get(k)
		if v == "SECRET_"+k {
			v = im.moved(im.varName(k))
		} else {
			v = url.QueryEscape(v)
		}
		parts = append(parts, url.QueryEscape(k)+"="+v)
	}
	u.RawQuery = ""
	return u.String() + "?" + strings.Join(parts, "&")
}

// secretArgs replaces the values of flags like --token xyz or
// --api-key=xyz.
func (im *Imported) secretArgs(args []string) []string {
	out := make([]string, len(args))
	copy(out, args)
	for i := 0; i < len(out); i++ {
		a := out[i]
		if !strings.HasPrefix(a, "-") || !secretWord.MatchString(a) {
			continue
		}
		flag := strings.TrimLeft(a, "-")
		if f, v, ok := strings.Cut(flag, "="); ok {
			if !envRef.MatchString(v) {
				out[i] = a[:len(a)-len(flag)] + f + "=" + im.moved(im.varName(f))
			}
			continue
		}
		if i+1 < len(out) && !strings.HasPrefix(out[i+1], "-") && !envRef.MatchString(out[i+1]) {
			out[i+1] = im.moved(im.varName(flag))
			i++
		}
	}
	return out
}

func hasAuthorization(h map[string]string) bool {
	for k := range h {
		if strings.EqualFold(k, "Authorization") {
			return true
		}
	}
	return false
}
