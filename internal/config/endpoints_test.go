// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeIn(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestEndpointsInlineAndDir(t *testing.T) {
	path := write(t, `
endpoints:
  chat: { model: fast, system: Be brief. }
keys:
  - { name: app, hash: "sha256:`+strings.Repeat("a", 64)+`", endpoints: [chat, summarize] }
`)
	dir := filepath.Join(filepath.Dir(path), "endpoints")
	writeIn(t, dir, "summarize.yaml", `
model: ${SUMMARY_MODEL:-claude}
template: "Summarise for $5: {{ body }}"
variables:
  body: { type: text, max_length: 20000 }
`)
	writeIn(t, dir, "notes.txt", "ignored")
	writeIn(t, dir, ".hidden.yaml", "ignored: true")
	cfg, src, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if src.EndpointsPath != dir || len(cfg.Endpoints) != 2 {
		t.Fatalf("path %s, endpoints %+v", src.EndpointsPath, cfg.Endpoints)
	}
	s := cfg.Endpoints["summarize"]
	if s.Model != "claude" || s.Template != "Summarise for $5: {{ body }}" || s.Variables["body"].Type != VarText {
		t.Errorf("summarize = %+v", s)
	}
}

func TestEndpointsDirErrors(t *testing.T) {
	cases := map[string]func(dir string){
		"defined twice": func(dir string) { writeIn(t, dir, "chat.yaml", "model: m") },
		"yaml and yml": func(dir string) {
			writeIn(t, dir, "x.yaml", "model: m")
			writeIn(t, dir, "x.yml", "model: m")
		},
		"unknown field": func(dir string) { writeIn(t, dir, "x.yaml", "model: m\nsytem: typo") },
		"bad slug":      func(dir string) { writeIn(t, dir, "Bad Name.yaml", "model: m") },
	}
	for name, setup := range cases {
		path := write(t, "endpoints:\n  chat: { model: m }\n")
		setup(filepath.Join(filepath.Dir(path), "endpoints"))
		if _, _, err := Load(Options{Path: path, Getenv: env(nil)}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestEndpointsPathResolution(t *testing.T) {
	c := &Config{}
	if got := c.EndpointsPath("/etc/pg/promptgate.yaml"); got != filepath.Join("/etc/pg", "endpoints") {
		t.Errorf("default: %s", got)
	}
	c.EndpointsDir = "prompts"
	if got := c.EndpointsPath("/etc/pg/promptgate.yaml"); got != filepath.Join("/etc/pg", "prompts") {
		t.Errorf("relative: %s", got)
	}
	abs := filepath.Join(t.TempDir(), "eps")
	c.EndpointsDir = abs
	if got := c.EndpointsPath("/etc/pg/promptgate.yaml"); got != abs {
		t.Errorf("absolute: %s", got)
	}
	if eps, err := LoadEndpointsDir(abs, env(nil)); err != nil || eps != nil {
		t.Errorf("a missing dir is fine: %v %v", eps, err)
	}
}

func TestEndpointValidation(t *testing.T) {
	cases := map[string]string{
		"no model":             "endpoints: { e: { system: hi } }",
		"bad slug":             "endpoints: { Upper: { model: m } }",
		"reserved param":       "endpoints: { e: { model: m, params: { messages: [] } } }",
		"reserved client":      "endpoints: { e: { model: m, client_params: [model] } }",
		"bad var name":         "endpoints: { e: { model: m, variables: { 1x: {} } } }",
		"input reserved":       "endpoints: { e: { model: m, variables: { input: {} } } }",
		"bad type":             "endpoints: { e: { model: m, variables: { x: { type: number } } } }",
		"enum without value":   "endpoints: { e: { model: m, variables: { x: { type: enum } } } }",
		"values w/o enum":      "endpoints: { e: { model: m, variables: { x: { values: [a] } } } }",
		"min above max":        "endpoints: { e: { model: m, variables: { x: { type: int, min: 5, max: 1 } } } }",
		"negative length":      "endpoints: { e: { model: m, variables: { x: { max_length: -1 } } } }",
		"unknown key endpoint": `keys: [{ name: k, hash: "sha256:` + strings.Repeat("b", 64) + `", endpoints: [nope] }]`,
		"unknown guard scope":  "guardrails: { endpoints: { nope: { pii: {} } } }",
		"mount without slash":  "surfaces: { ai_gateway: { mount: gw } }",
		"mount trailing slash": "surfaces: { ai_gateway: { mount: /gw/ } }",
		"mount on /v1":         "surfaces: { ai_gateway: { mount: /v1/gw } }",
		"mount wildcard":       "surfaces: { ai_gateway: { mount: \"/{x}\" } }",
	}
	for name, body := range cases {
		if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestSurfacesDefaultAndScopes(t *testing.T) {
	cfg, _, err := Load(Options{Path: write(t, `
surfaces: { ai_gateway: { mount: /prompts } }
endpoints: { e: { model: m } }
limits: { endpoints: { e: 10/m, "*": 100/m } }
budgets: { endpoints: { e: { daily_usd: 1 } } }
guardrails: { endpoints: { e: { pii: {} } } }
`), Getenv: env(nil)})
	if err != nil || cfg.Surfaces.AIGateway.Mount != "/prompts" || len(cfg.Limits.Endpoints) != 2 {
		t.Fatalf("%v %+v", err, cfg)
	}
	if Default().Surfaces.AIGateway.Mount != DefaultGatewayMount {
		t.Error("default mount")
	}
}

func TestSchemaFiles(t *testing.T) {
	path := write(t, `
endpoints:
  sum:
    model: m
    output_schema: schemas/summary.json
    output_retries: 2
  order:
    model: m
    template: "{{ id }}"
    input_schema: { type: object, properties: { id: { type: string } } }
`)
	writeIn(t, filepath.Join(filepath.Dir(path), "schemas"), "summary.json", `{"type": "object", "required": ["title"]}`)
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil)})
	if err != nil {
		t.Fatal(err)
	}
	s, ok := cfg.Endpoints["sum"].OutputSchema.(map[string]any)
	if !ok || s["type"] != "object" {
		t.Errorf("file schema: %#v", cfg.Endpoints["sum"].OutputSchema)
	}
	for name, body := range map[string]string{
		"missing file":     "endpoints: { e: { model: m, output_schema: nope.json } }",
		"both inputs":      "endpoints: { e: { model: m, template: x, input_schema: {}, variables: { v: {} } } }",
		"retries w/o":      "endpoints: { e: { model: m, output_retries: 1 } }",
		"too many retries": "endpoints: { e: { model: m, output_schema: {}, output_retries: 4 } }",
		"stream + schema":  "endpoints: { e: { model: m, output_schema: {}, stream: true } }",
		"bad overflow":     "endpoints: { e: { model: m, sessions: { overflow: drop } } }",
		"negative ttl":     "endpoints: { e: { model: m, sessions: { ttl: -1s } } }",
		"negative max":     "sessions: { max: -1 }",
		"calm below 1":     "anomalies: { sensitivity: 0.5 }",
	} {
		if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

func TestRouteValidation(t *testing.T) {
	ok := `endpoints:
  e:
    model: m
    template: "{{ p }}"
    variables: { p: {} }
    routes:
      - name: long
        when: { input_tokens: { gt: 8000 }, time_of_day: { between: ["22:00", "06:00"] }, weekdays: [mon, fri] }
        use: { model: big }
      - name: vip
        when: { vars: { p: { in: [a, b] } }, keys: [k], users: [u] }
        use: { params: { temperature: 0 } }
`
	if _, _, err := Load(Options{Path: write(t, ok), Getenv: env(nil)}); err != nil {
		t.Fatal(err)
	}
	for name, route := range map[string]string{
		"no name":       "{ use: { model: x } }",
		"no use":        "{ name: r }",
		"reserved":      "{ name: r, use: { params: { messages: [] } } }",
		"empty compare": "{ name: r, when: { messages: {} }, use: { model: x } }",
		"bad time":      `{ name: r, when: { time_of_day: { between: ["8:00", "25:00"] } }, use: { model: x } }`,
		"one time":      `{ name: r, when: { time_of_day: { between: ["08:00"] } }, use: { model: x } }`,
		"bad weekday":   "{ name: r, when: { weekdays: [monday] }, use: { model: x } }",
		"two matchers":  "{ name: r, when: { vars: { p: { eq: a, in: [b] } } }, use: { model: x } }",
		"bad regexp":    `{ name: r, when: { vars: { p: { matches: "(" } } }, use: { model: x } }`,
		"unknown field": "{ name: r, when: { tokens: 1 }, use: { model: x } }",
	} {
		body := "endpoints: { e: { model: m, routes: [ " + route + " ] } }"
		if _, _, err := Load(Options{Path: write(t, body), Getenv: env(nil)}); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
	dup := "endpoints: { e: { model: m, routes: [ { name: r, use: { model: x } }, { name: r, use: { model: y } } ] } }"
	if _, _, err := Load(Options{Path: write(t, dup), Getenv: env(nil)}); err == nil {
		t.Error("duplicate route names: loaded")
	}
}

func TestEndpointsOverlay(t *testing.T) {
	path := write(t, "version: 1\n")
	dir := filepath.Join(filepath.Dir(path), "endpoints")
	writeIn(t, dir, "old.yaml", "model: m")
	writeIn(t, dir, "keep.yaml", "model: m")
	cfg, _, err := Load(Options{Path: path, Getenv: env(nil), Files: Overlay{
		filepath.Join(dir, "new.yaml"): []byte("model: n\n"), // about to be created
		filepath.Join(dir, "old.yaml"): nil,                  // about to be removed
		filepath.Join(dir, "keep.yml"): nil,                  // no such file: ignored
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.Endpoints["old"]; ok || cfg.Endpoints["new"].Model != "n" || cfg.Endpoints["keep"].Model != "m" {
		t.Errorf("endpoints %v", cfg.Endpoints)
	}
	if _, _, err := Load(Options{Path: path, Getenv: env(nil), Files: Overlay{filepath.Join(dir, "keep.yaml"): []byte("nope: 1\n")}}); err == nil {
		t.Error("an overlaid endpoint file is validated")
	}
}
