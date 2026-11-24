// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentcfg

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Env is where an agent's config files are.
type Env struct {
	Home, Cwd string
	GOOS      string
	AppData   string // %APPDATA% on Windows
	// ClaudeDir and CodexDir are $CLAUDE_CONFIG_DIR and $CODEX_HOME,
	// where those agents keep their config instead of ~/.claude, ~/.codex.
	ClaudeDir, CodexDir string
}

// Location is an agent config file that may list MCP servers.
type Location struct{ Agent, Path string }

// Locations lists the files import looks at, project files first.
func Locations(e Env) []Location {
	return []Location{
		{"Claude Code", filepath.Join(e.Cwd, ".mcp.json")},
		{"Cursor", filepath.Join(e.Cwd, ".cursor", "mcp.json")},
		{"VS Code", filepath.Join(e.Cwd, ".vscode", "mcp.json")},
		{"Claude Code", filepath.Join(e.Home, ".claude.json")},
		{"Cursor", filepath.Join(e.Home, ".cursor", "mcp.json")},
		{"Claude Desktop", desktopConfig(e)},
	}
}

func desktopConfig(e Env) string {
	switch e.GOOS {
	case "darwin":
		return filepath.Join(e.Home, "Library", "Application Support", "Claude", "claude_desktop_config.json")
	case "windows":
		return filepath.Join(e.AppData, "Claude", "claude_desktop_config.json")
	}
	return filepath.Join(e.Home, ".config", "Claude", "claude_desktop_config.json")
}

// Target is the gateway an agent should use.
type Target struct {
	URL    string // the MCP endpoint, e.g. http://127.0.0.1:7878/mcp
	KeyEnv string // the variable holding the agent's pg_ key
	// Key is the key itself, when one was just created: Claude Desktop
	// can't read variables and needs it written into its config.
	Key    string
	Binary string // this promptgate binary, for promptgate mcp connect
}

// EntryName is what agents call the gateway.
const EntryName = "promptgate"

// Agent describes how one agent connects to the gateway.
type Agent struct {
	Name string
	// Path is the file setup writes; global picks the user-wide one.
	Path func(e Env, global bool) string
	// Entry renders the agent's config entry for the gateway.
	Entry func(t Target) string
	// Merge adds the entry to the file's current content (nil: no file).
	Merge func(raw []byte, t Target, force bool) ([]byte, error)
}

// Agents are the agents setup knows, by name.
var Agents = map[string]Agent{
	"claude-code": {Name: "Claude Code",
		Path: func(e Env, global bool) string {
			if global {
				return filepath.Join(e.Home, ".claude.json")
			}
			return filepath.Join(e.Cwd, ".mcp.json")
		},
		Entry: func(t Target) string {
			return entryJSON(map[string]any{"type": "http", "url": t.URL,
				"headers": map[string]string{"Authorization": "Bearer ${" + t.KeyEnv + "}"}})
		}},
	"cursor": {Name: "Cursor",
		Path: func(e Env, global bool) string {
			if global {
				return filepath.Join(e.Home, ".cursor", "mcp.json")
			}
			return filepath.Join(e.Cwd, ".cursor", "mcp.json")
		},
		Entry: func(t Target) string {
			return entryJSON(map[string]any{"url": t.URL, "headers": map[string]string{"Authorization": "Bearer ${env:" + t.KeyEnv + "}"}})
		}},
	"claude-desktop": {Name: "Claude Desktop",
		Path: func(e Env, _ bool) string { return desktopConfig(e) },
		Entry: func(t Target) string {
			key := t.Key
			if key == "" {
				key = "pg_… (paste the key here)"
			}
			// Claude Desktop starts local programs only: the stdio shim
			// carries its requests to the gateway.
			return entryJSON(map[string]any{"command": t.Binary, "args": []string{"mcp", "connect", "--url", t.URL},
				"env": map[string]string{t.KeyEnv: key}})
		}},
	"codex": {Name: "Codex",
		Path: func(e Env, _ bool) string {
			return filepath.Join(or(e.CodexDir, filepath.Join(e.Home, ".codex")), "config.toml")
		},
		Entry: codexEntry,
		Merge: mergeTOML},
}

func init() {
	for n, a := range Agents {
		if a.Merge == nil {
			a.Merge = mergeJSON(a.Entry)
			Agents[n] = a
		}
	}
}

func entryJSON(v any) string {
	b, _ := json.Marshal(v, json.Deterministic(true))
	return string(b)
}

// ErrExists means the agent already has a promptgate entry.
var ErrExists = errors.New("the agent already has a " + EntryName + " entry (--force replaces it)")

// mergeJSON sets mcpServers.promptgate in a JSON config, keeping the
// rest of it.
func mergeJSON(render func(Target) string) func([]byte, Target, bool) ([]byte, error) {
	return func(raw []byte, t Target, force bool) ([]byte, error) {
		if len(strings.TrimSpace(string(raw))) == 0 {
			raw = []byte("{}")
		}
		servers := jsontext.Value(`{}`)
		var f [1]jsonsniff.Field
		if err := jsonsniff.FindInto(raw, f[:], "mcpServers"); err != nil {
			return nil, fmt.Errorf("not a JSON object: %w", err)
		}
		if f[0].Found {
			servers = f[0].Raw(raw)
			var g [1]jsonsniff.Field
			if err := jsonsniff.FindInto(servers, g[:], EntryName); err != nil {
				return nil, fmt.Errorf("mcpServers: %w", err)
			}
			if g[0].Found && !force {
				return nil, ErrExists
			}
		}
		servers, err := jsonsniff.Set(servers, EntryName, []byte(render(t)))
		if err != nil {
			return nil, err
		}
		out, err := jsonsniff.Set(raw, "mcpServers", servers)
		if err != nil {
			return nil, err
		}
		v := jsontext.Value(out)
		if err := v.Indent(jsontext.WithIndent("  ")); err != nil {
			return nil, err
		}
		return append(v, '\n'), nil
	}
}

func codexEntry(t Target) string {
	return fmt.Sprintf("[mcp_servers.%s]\nurl = %q\nbearer_token_env_var = %q\n", EntryName, t.URL, t.KeyEnv)
}

// mergeTOML adds the [mcp_servers.promptgate] table to a Codex config,
// replacing the old one with force. Text only: the rest of the file is
// kept byte for byte, without a TOML library in the binary.
func mergeTOML(raw []byte, t Target, force bool) ([]byte, error) {
	header := "[mcp_servers." + EntryName + "]"
	lines := strings.SplitAfter(string(raw), "\n")
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == header {
			start = i
			break
		}
	}
	entry := codexEntry(t)
	if start < 0 {
		s := string(raw)
		if s != "" && !strings.HasSuffix(s, "\n") {
			s += "\n"
		}
		if s != "" {
			s += "\n"
		}
		return []byte(s + entry), nil
	}
	if !force {
		return nil, ErrExists
	}
	end := len(lines)
	for i := start + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "[") {
			end = i
			break
		}
	}
	tail := strings.Join(lines[end:], "")
	if tail != "" {
		entry += "\n"
	}
	return []byte(strings.Join(lines[:start], "") + entry + tail), nil
}

// Names lists the agents, sorted.
func Names() []string { return []string{"claude-code", "claude-desktop", "codex", "cursor"} }

// GatewayURL is where agents reach the MCP gateway of cfg: the listen
// address, with a wildcard host as 127.0.0.1.
func GatewayURL(cfg *config.Config) string {
	host := cfg.Server.Listen
	for _, wild := range []string{"0.0.0.0:", "[::]:", ":"} {
		if strings.HasPrefix(host, wild) {
			host = "127.0.0.1:" + strings.TrimPrefix(host, wild)
			break
		}
	}
	return "http://" + host + cfg.Surfaces.MCPGateway.Mount
}
