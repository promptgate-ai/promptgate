// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

var (
	providerCols = []col{{"preset", "Preset", "same as the name"}, {"base_url", "Base URL", "the preset's"},
		{"api_key", "API key", "${PROVIDER_API_KEY}"}, {"timeout", "Timeout", "10m"}}
	aliasCols = []col{{"provider", "Provider", "openai"}, {"model", "Model", "gpt-4.1-mini"},
		{"fallbacks", "Fallbacks", "fast, anthropic:claude-haiku-4-5"}}
	// formKeys are the keys a row's fields own; others (headers, system,
	// params, …) are kept as written.
	formKeys = map[string][]string{"providers": {"preset", "base_url", "api_key", "timeout"}, "models": {"provider", "model", "fallbacks"}}
)

type providersPage struct {
	Base, Error        string
	Providers, Aliases scopeTable
	PCols, ACols       []col
	Presets, Inline    []string
	Valid              bool
	Diff               []textdiff.Line
	Removed, Added     int
}

func (u *UI) providersData(d *configedit.Doc) *providersPage {
	p := &providersPage{PCols: providerCols, ACols: aliasCols}
	names := u.scopeNames()
	for _, n := range names["providers"] {
		if n != "*" {
			p.Presets = append(p.Presets, n)
		}
	}
	read := func(section string) []map[string]string {
		var rows []map[string]string
		for _, e := range entries(d, section) {
			row := map[string]string{"name": e[0].Value}
			for _, kv := range entries2(e[1]) {
				switch v := kv[1]; {
				case kv[0].Value == "fallbacks" && v.Kind == yaml.SequenceNode:
					var list []string
					for _, c := range v.Content {
						list = append(list, c.Value)
					}
					row["fallbacks"] = strings.Join(list, ", ")
				case kv[0].Value == "api_key" && !strings.HasPrefix(v.Value, "${"):
					row["api_key"], row["inline"] = "", "1"
					p.Inline = append(p.Inline, e[0].Value)
				default:
					row[kv[0].Value] = v.Value
				}
			}
			rows = append(rows, row)
		}
		return rows
	}
	p.Providers = scopeTable{Key: "providers", Label: "Providers", Names: p.Presets, Rows: read("providers")}
	p.Aliases = scopeTable{Key: "models", Label: "Model aliases", Rows: read("models")}
	return p
}

func (u *UI) providersPage(w http.ResponseWriter, r *http.Request, s *session) {
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "providers", err)
		return
	}
	p := u.providersData(d)
	p.Base = f.Hash
	u.render(w, r, s, http.StatusOK, "providers", page{Title: "Providers & models", Active: "providers", Data: p})
}

func (u *UI) providersSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	_, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "providers", err)
		return
	}
	p := u.providersData(d)
	p.Base = r.PostFormValue("base")
	posted := postedRows(r.PostForm, append(append([]col(nil), providerCols...), aliasCols...))
	p.Providers.Rows, p.Aliases.Rows = posted["providers"], posted["models"]
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.render(w, r, s, status, "providers", page{Title: "Providers & models", Active: "providers", Data: p})
	}
	change := func(d *configedit.Doc) error {
		for _, section := range []string{"providers", "models"} {
			m, err := sectionNode(d, section, posted[section])
			if err != nil {
				return err
			}
			if len(m.Content) == 0 {
				d.Delete(section)
			} else if err := d.Merge(m, section); err != nil {
				return err
			}
		}
		return nil
	}
	if u.editConfig(w, r, s, p.Base, change, "providers_save", "providers and models", show) {
		u.redirect(w, r, "/policies/providers?done=policy")
	}
}

// sectionNode builds providers: or models: from the rows: the fields a
// row owns from the form, everything else as it was written.
func sectionNode(d *configedit.Doc, section string, rows []map[string]string) (*yaml.Node, error) {
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	seen := map[string]bool{}
	for _, row := range rows {
		name := row["name"]
		switch {
		case name == "":
			return nil, fmt.Errorf("%s: an entry has no name", section)
		case seen[name]:
			return nil, fmt.Errorf("%s.%s is listed twice", section, name)
		}
		seen[name] = true
		entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		old := d.Get(section, name)
		for _, k := range formKeys[section] {
			v := row[k]
			if k == "api_key" && v == "" { // a key written in plain text is kept
				if n := d.Get(section, name, "api_key"); n != nil && !strings.HasPrefix(n.Value, "${") {
					entry.Content = append(entry.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, n)
				}
				continue
			}
			if v == "" {
				continue
			}
			var val any = v
			if k == "fallbacks" {
				var list []string
				for _, f := range strings.Split(v, ",") {
					if f = strings.TrimSpace(f); f != "" {
						list = append(list, f)
					}
				}
				val = list
			}
			n, err := configedit.Node(val)
			if err != nil {
				return nil, err
			}
			if k == "fallbacks" {
				n.Style = yaml.FlowStyle
			}
			entry.Content = append(entry.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, n)
		}
		if old != nil && old.Kind == yaml.MappingNode {
			for _, kv := range entries2(old) {
				if !slices.Contains(formKeys[section], kv[0].Value) {
					entry.Content = append(entry.Content, kv[0], kv[1])
				}
			}
		}
		out.Content = append(out.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, entry)
	}
	return out, nil
}
