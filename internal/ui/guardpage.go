// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// guardScopes are the override levels under guardrails:.
var guardScopes = []struct{ Key, Label string }{{"models", "Model alias"}, {"endpoints", "Endpoint"}, {"mcp", "MCP server"}, {"apis", "API"}, {"keys", "Key"}}

// guardPage is the guardrails editor's data.
type guardPage struct {
	Scope, Label, Content, Base, Error string
	Overrides                          []link
	Guards                             []string
	Names                              map[string][]string
	Valid                              bool
	Diff                               []textdiff.Line
	Removed, Added                     int
}

// guardPath is where a scope's rules live: "global", or
// "models:<alias>", "endpoints:<name>", "keys:<name>".
func guardPath(scope string) ([]string, string, error) {
	if scope == "" || scope == "global" {
		return []string{"guardrails"}, "Every request", nil
	}
	kind, name, ok := strings.Cut(scope, ":")
	i := slices.IndexFunc(guardScopes, func(s struct{ Key, Label string }) bool { return s.Key == kind })
	if !ok || i < 0 || name == "" || strings.ContainsAny(name, "\n\r\t") {
		return nil, "", fmt.Errorf("unknown scope %q", scope)
	}
	return []string{"guardrails", kind, name}, guardScopes[i].Label + " " + name, nil
}

// scopeRules renders a scope's rules as written; the global rules
// without the override sections.
func scopeRules(d *configedit.Doc, path []string) (string, error) {
	n := d.Get(path...)
	if n == nil || n.Kind != yaml.MappingNode {
		return "", nil
	}
	if len(path) == 1 {
		g := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, kv := range entries2(n) {
			if !slices.ContainsFunc(guardScopes, func(s struct{ Key, Label string }) bool { return s.Key == kv[0].Value }) {
				g.Content = append(g.Content, kv[0], kv[1])
			}
		}
		n = g
	}
	if len(n.Content) == 0 {
		return "", nil
	}
	out, err := yaml.Marshal(n)
	return string(out), err
}

func (u *UI) guardrails(w http.ResponseWriter, r *http.Request, s *session) {
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "guardrails", err)
		return
	}
	q := r.URL.Query()
	scope := q.Get("scope")
	if kind, name := q.Get("kind"), strings.TrimSpace(q.Get("name")); kind != "" && name != "" {
		scope = kind + ":" + name // the "override for" picker
	}
	path, label, err := guardPath(scope)
	if err != nil {
		u.notFound(w, r, s)
		return
	}
	content, err := scopeRules(d, path)
	if err != nil {
		u.fail(w, "guardrails", err)
		return
	}
	p := u.guardView(d, or(scope, "global"), label, content, f.Hash)
	u.render(w, r, s, http.StatusOK, "guardrails", page{Title: "Guardrails", Active: "guardrails", Data: p})
}

func (u *UI) guardView(d *configedit.Doc, scope, label, content, base string) *guardPage {
	p := &guardPage{Scope: scope, Label: label, Content: content, Base: base, Guards: guard.Names(), Names: u.scopeNames()}
	p.Overrides = append(p.Overrides, link{"Every request", u.opts.Mount + "/policies/guardrails"})
	for _, gs := range guardScopes {
		for _, e := range entries(d, "guardrails", gs.Key) {
			p.Overrides = append(p.Overrides, link{gs.Label + " " + e[0].Value,
				u.opts.Mount + "/policies/guardrails?scope=" + gs.Key + ":" + e[0].Value})
		}
	}
	return p
}

func (u *UI) guardrailsSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	scope := r.PostFormValue("scope")
	path, label, err := guardPath(scope)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	content := strings.ReplaceAll(r.PostFormValue("content"), "\r\n", "\n")
	_, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "guardrails", err)
		return
	}
	p := u.guardView(d, or(scope, "global"), label, content, r.PostFormValue("base"))
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.render(w, r, s, status, "guardrails", page{Title: "Guardrails", Active: "guardrails", Data: p})
	}
	change := func(d *configedit.Doc) error { return setRules(d, path, content) }
	if u.editConfig(w, r, s, p.Base, change, "guardrails_save", strings.Join(path, "."), show) {
		u.redirect(w, r, "/policies/guardrails?done=policy&scope="+p.Scope)
	}
}

// setRules writes a scope's rules from YAML; empty removes the scope.
func setRules(d *configedit.Doc, path []string, content string) error {
	rules := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if strings.TrimSpace(content) != "" {
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			return err
		}
		if len(doc.Content) > 0 {
			if rules = doc.Content[0]; rules.Kind != yaml.MappingNode {
				return errors.New("the rules must be guard names with their settings, e.g. pii: {action: mask}")
			}
		}
	}
	for _, kv := range entries2(rules) {
		if slices.ContainsFunc(guardScopes, func(s struct{ Key, Label string }) bool { return s.Key == kv[0].Value }) {
			return fmt.Errorf("%s: overrides per %s have their own scope — pick it above", kv[0].Value, kv[0].Value)
		}
	}
	if len(path) == 1 { // global: keep the override sections
		if n := d.Get("guardrails"); n != nil && n.Kind == yaml.MappingNode {
			for _, kv := range entries2(n) {
				if slices.ContainsFunc(guardScopes, func(s struct{ Key, Label string }) bool { return s.Key == kv[0].Value }) {
					rules.Content = append(rules.Content, kv[0], kv[1])
				}
			}
		}
	}
	if len(rules.Content) == 0 {
		d.Delete(path...)
		for i := len(path) - 1; i > 0; i-- { // drop parents left empty
			if n := d.Get(path[:i]...); n != nil && n.Kind == yaml.MappingNode && len(n.Content) == 0 {
				d.Delete(path[:i]...)
			}
		}
		return nil
	}
	return d.Merge(rules, path...)
}
