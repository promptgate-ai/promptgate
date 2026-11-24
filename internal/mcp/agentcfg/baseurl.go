// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentcfg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Route sends an agent's model requests through PromptGate: it sets the
// agent's base URL in its own config file, so the agent needs no
// environment variable.
type Route struct {
	Name    string
	Command string // the agent's program, to detect it
	Dir     func(e Env) string
	Path    func(e Env) string
	// Note is shown before asking: what the routing needs.
	Note string
	// Set routes the file's content to url; Unset removes the routing
	// when it points at url, reporting whether it changed anything.
	Set   func(raw []byte, url string) ([]byte, error)
	Unset func(raw []byte, url string) ([]byte, bool, error)
}

// Installed reports whether the agent seems to be on this machine: its
// program is on the PATH (lookPath, nil: exec.LookPath) or its config
// directory exists.
func (r Route) Installed(e Env, lookPath func(string) (string, error)) bool {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if _, err := lookPath(r.Command); err == nil {
		return true
	}
	return dirExists(r.Dir(e))
}

// Slug is the agent's name on the command line: claude-code, codex.
func (r Route) Slug() string { return strings.ReplaceAll(strings.ToLower(r.Name), " ", "-") }

// RouteNames lists the agents connect knows.
func RouteNames() []string {
	out := make([]string, len(Routes))
	for i, r := range Routes {
		out[i] = r.Slug()
	}
	return out
}

// Routes are the agents whose base URL setup can set, in the order it
// asks.
var Routes = []Route{
	{Name: "Claude Code", Command: "claude",
		Dir: func(e Env) string { return or(e.ClaudeDir, filepath.Join(e.Home, ".claude")) },
		Path: func(e Env) string {
			return filepath.Join(or(e.ClaudeDir, filepath.Join(e.Home, ".claude")), "settings.json")
		},
		Note: "Sets ANTHROPIC_BASE_URL in its settings. Works with an API key and with a Pro/Max subscription.",
		Set:  setClaudeBaseURL, Unset: unsetClaudeBaseURL},
	{Name: "Codex", Command: "codex",
		Dir: func(e Env) string { return or(e.CodexDir, filepath.Join(e.Home, ".codex")) },
		Path: func(e Env) string {
			return filepath.Join(or(e.CodexDir, filepath.Join(e.Home, ".codex")), "config.toml")
		},
		Note: "Adds a PromptGate model provider that uses $OPENAI_API_KEY. A ChatGPT sign-in doesn't go through PromptGate.",
		Set:  setCodexBaseURL, Unset: unsetCodexBaseURL},
}

// ModelURL is where agents send model requests: the gateway's address,
// with a wildcard listen address made local.
func ModelURL(cfg *config.Config) string {
	return strings.TrimSuffix(GatewayURL(cfg), cfg.Surfaces.MCPGateway.Mount)
}

const claudeVar = "ANTHROPIC_BASE_URL"

// setClaudeBaseURL sets env.ANTHROPIC_BASE_URL in Claude Code's
// settings.json, keeping everything else.
func setClaudeBaseURL(raw []byte, url string) ([]byte, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		raw = []byte("{}")
	}
	env, err := claudeEnv(raw)
	if err != nil {
		return nil, err
	}
	quoted, _ := json.Marshal(url)
	if env, err = jsonsniff.Set(env, claudeVar, quoted); err != nil {
		return nil, err
	}
	return indent(raw, "env", env)
}

func unsetClaudeBaseURL(raw []byte, url string) ([]byte, bool, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return raw, false, nil
	}
	env, err := claudeEnv(raw)
	if err != nil {
		return nil, false, err
	}
	var f [1]jsonsniff.Field
	if err := jsonsniff.FindInto(env, f[:], claudeVar); err != nil || !f[0].Found {
		return raw, false, err
	}
	var cur string
	if json.Unmarshal(f[0].Raw(env), &cur) != nil || cur != url {
		return raw, false, nil // someone else's base URL: leave it
	}
	if env, err = jsonsniff.Remove(env, claudeVar); err != nil {
		return nil, false, err
	}
	out, err := indent(raw, "env", env)
	return out, err == nil, err
}

func claudeEnv(raw []byte) ([]byte, error) {
	var f [1]jsonsniff.Field
	if err := jsonsniff.FindInto(raw, f[:], "env"); err != nil {
		return nil, fmt.Errorf("not a JSON object: %w", err)
	}
	if !f[0].Found {
		return []byte("{}"), nil
	}
	env := f[0].Raw(raw)
	if !strings.HasPrefix(strings.TrimSpace(string(env)), "{") {
		return nil, fmt.Errorf("env is not an object")
	}
	return env, nil
}

// indent sets key in raw and lays the document out with two-space
// indentation, as Claude Code writes it.
func indent(raw []byte, key string, value []byte) ([]byte, error) {
	out, err := jsonsniff.Set(raw, key, value)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, out, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func dirExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// codexProvider is the model provider setup adds to Codex.
const codexProvider = "promptgate"

func codexTable(url string) string {
	return "[model_providers." + codexProvider + "]\nname = \"PromptGate\"\nbase_url = " + strconv.Quote(url+"/v1") +
		"\nenv_key = \"OPENAI_API_KEY\"\nwire_api = \"responses\"\n"
}

// setCodexBaseURL makes PromptGate Codex's model provider: the
// top-level model_provider key and a [model_providers.promptgate]
// table. Text only, like mergeTOML: the rest stays byte for byte.
func setCodexBaseURL(raw []byte, url string) ([]byte, error) {
	lines, _ := dropTable(splitLines(raw), "[model_providers."+codexProvider+"]")
	top := firstTable(lines)
	key := "model_provider = \"" + codexProvider + "\"\n"
	replaced := false
	for i := range top {
		if k, _, ok := strings.Cut(lines[i], "="); ok && strings.TrimSpace(k) == "model_provider" {
			lines[i], replaced = key, true
		}
	}
	if !replaced {
		lines = append([]string{key}, lines...)
	}
	s := strings.Join(lines, "")
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s + "\n" + codexTable(url)), nil
}

func unsetCodexBaseURL(raw []byte, url string) ([]byte, bool, error) {
	lines := splitLines(raw)
	header := "[model_providers." + codexProvider + "]"
	start := -1
	for i, l := range lines {
		if strings.TrimSpace(l) == header {
			start = i
		}
	}
	if start < 0 || !strings.Contains(strings.Join(lines[start:], ""), strconv.Quote(url+"/v1")) {
		return raw, false, nil
	}
	lines, _ = dropTable(lines, header)
	for i := range firstTable(lines) {
		if k, v, ok := strings.Cut(lines[i], "="); ok && strings.TrimSpace(k) == "model_provider" &&
			strings.TrimSpace(v) == strconv.Quote(codexProvider) {
			lines = append(lines[:i], lines[i+1:]...)
			break
		}
	}
	return []byte(strings.TrimRight(strings.Join(lines, ""), "\n") + "\n"), true, nil
}

func splitLines(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	return strings.SplitAfter(string(raw), "\n")
}

// firstTable returns the lines before the first table header: where
// top-level keys live.
func firstTable(lines []string) []string {
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "[") {
			return lines[:i]
		}
	}
	return lines
}

// dropTable removes a table and its keys, and the blank line before it.
func dropTable(lines []string, header string) ([]string, bool) {
	for i, l := range lines {
		if strings.TrimSpace(l) != header {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "[") {
				end = j
				break
			}
		}
		start := i
		if start > 0 && strings.TrimSpace(lines[start-1]) == "" {
			start--
		}
		return append(lines[:start:start], lines[end:]...), true
	}
	return lines, false
}
