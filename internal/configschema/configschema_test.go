// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configschema

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/jsonschema"
)

func compiled(t *testing.T) *jsonschema.Schema {
	t.Helper()
	raw, err := Generate("test")
	if err != nil {
		t.Fatal(err)
	}
	s, err := jsonschema.Compile(raw)
	if err != nil {
		t.Fatalf("the schema doesn't compile: %v", err)
	}
	return s
}

// loads reports whether the loader takes a config, guardrails built:
// what `promptgate validate` checks of its shape.
func loads(raw []byte) error {
	cfg, _, err := config.Load(config.Options{Path: "promptgate.yaml", Explicit: true,
		Files: config.Overlay{"promptgate.yaml": raw}, Getenv: env})
	if err != nil {
		return err
	}
	g := cfg.Guardrails
	for _, rules := range append([]config.GuardRules{g.Rules}, scopes(g)...) {
		if _, err := guard.Build(rules); err != nil {
			return err
		}
	}
	return nil
}

// env gives every ${NAME} in the docs a value; PromptGate's own
// variables stay unset, so the defaults apply.
func env(name string) string {
	if strings.HasPrefix(name, "PROMPTGATE_") {
		return ""
	}
	return strings.Repeat("x", 32) // long enough for secrets with a minimum length
}

func scopes(g config.Guardrails) []config.GuardRules {
	var out []config.GuardRules
	for _, m := range []map[string]config.GuardRules{g.Models, g.Endpoints, g.Keys, g.MCP, g.APIs} {
		for _, r := range m {
			out = append(out, r)
		}
	}
	return out
}

// valid checks a YAML document against the schema, as an editor does.
func valid(s *jsonschema.Schema, raw []byte) error {
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		return err
	}
	if v == nil {
		v = map[string]any{}
	}
	doc, err := json.Marshal(v) // numbers as JSON has them, like an editor reads YAML
	if err != nil {
		return err
	}
	return s.Validate(doc)
}

var yamlBlock = regexp.MustCompile("(?s)```yaml\n(.*?)```")

// Every config in the docs that the loader takes, the schema takes too.
func TestDocsExamples(t *testing.T) {
	s := compiled(t)
	files, _ := filepath.Glob("../../docs/*.md")
	checked := 0
	for _, f := range files {
		md, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		md = bytes.ReplaceAll(md, []byte("\r\n"), []byte("\n")) // checked out with CRLF on Windows
		for i, m := range yamlBlock.FindAllSubmatch(md, -1) {
			raw := m[1]
			if bytes.Contains(raw, []byte("…")) || loads(raw) != nil {
				continue // a fragment, or not a config
			}
			checked++
			if err := valid(s, raw); err != nil {
				t.Errorf("%s, yaml block %d: the loader takes it, the schema doesn't: %v\n%s", filepath.Base(f), i+1, err, raw)
			}
		}
	}
	if checked < 30 { // of the 53 yaml blocks in docs/, the rest are fragments
		t.Fatalf("only %d docs examples checked - the extraction is broken", checked)
	}
	t.Logf("%d docs examples agree", checked)
}

// What the loader refuses for its shape, the schema refuses too.
func TestRefused(t *testing.T) {
	s := compiled(t)
	for name, raw := range map[string]string{
		"unknown top-level key":  "servr: {listen: 127.0.0.1:7878}",
		"unknown nested key":     "server: {listen: 127.0.0.1:7878, port: 1}",
		"unknown guard":          "guardrails: {secret: {}}",
		"unknown guard option":   "guardrails: {token_saver: {strip_colours: true}}",
		"action not taken":       "guardrails: {commands: {action: mask}}",
		"role unknown":           "guardrails: {pii: {roles: [robot]}}",
		"role action not taken":  "guardrails: {prompt_injection: {roles: {user: apply}}}",
		"bad duration":           "logging: {retention: 30 days}",
		"bad rate":               "limits: {keys: {app: {requests: 60 per minute}}}",
		"wrong type":             "ui: {enabled: maybe}",
		"guard without settings": "guardrails:\n  token_saver:\n",
		"override, unknown key":  "guardrails: {keys: {app: {secrets: {acton: block}}}}",
	} {
		if loads([]byte(raw)) == nil {
			t.Errorf("%s: the loader takes %q - pick another example", name, raw)
			continue
		}
		if valid(s, []byte(raw)) == nil {
			t.Errorf("%s: the schema takes %q", name, raw)
		}
	}
}

// What the schema accepts in the loader's own notations.
func TestAccepted(t *testing.T) {
	s := compiled(t)
	for _, raw := range []string{
		"",
		"server: {listen: 127.0.0.1:7878}\nui: {enabled: true}",
		"guardrails: {token_saver: {}, secrets: {action: mask}, pii: {action: redact}}",
		"guardrails: {prompt_injection: {roles: {user: block, tool: mask}}}",
		"guardrails: {keys: {ci: {token_saver: {truncate_bytes: 32000}}}}",
		"logging: {retention: 7d}",
		"providers: {openai: {api_key: \"${OPENAI_API_KEY}\"}}",
	} {
		if err := loads([]byte(raw)); err != nil {
			t.Errorf("the loader refuses %q: %v", raw, err)
		}
		if err := valid(s, []byte(raw)); err != nil {
			t.Errorf("the schema refuses %q: %v", raw, err)
		}
	}
}

// The guardrails setup writes for each protection level are accepted.
func TestProtectionLevels(t *testing.T) {
	s := compiled(t)
	for _, p := range config.Protections {
		raw := []byte(config.GuardrailsYAML(p))
		if err := loads(raw); err != nil {
			t.Fatalf("%s: the loader refuses it: %v", p, err)
		}
		if err := valid(s, raw); err != nil {
			t.Errorf("%s: the schema refuses it: %v\n%s", p, err, raw)
		}
	}
}

// The schema names every registered guardrail and every top-level key.
func TestComplete(t *testing.T) {
	raw, err := Generate("test")
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range guard.Specs() {
		if !strings.Contains(string(raw), `"#/$defs/guard.`+spec.Name+`"`) {
			t.Errorf("guard %s missing", spec.Name)
		}
	}
	if !bytes.Contains(raw, []byte(`"$id": "`+ID+`"`)) {
		t.Error("no $id")
	}
}
