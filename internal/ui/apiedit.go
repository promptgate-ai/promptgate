// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// apiTemplate starts a new API entry.
const apiTemplate = `url: https://api.example.com/v1
# methods: [GET, POST]
# Credentials stay in PromptGate — an OAuth connection …
# oauth: github
# … or headers with an ${ENV} reference:
headers:
  set:
    Authorization: Bearer ${EXAMPLE_TOKEN}
  # forward: [accept, content-type]   # only these caller headers
# timeout: 30s
# retries: 1
# private: true   # an internal service: skips the SSRF check
`

func (u *UI) apiEdit(w http.ResponseWriter, r *http.Request, s *session) {
	name := r.PathValue("name")
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "api", err)
		return
	}
	p := mcpEditPage{Name: name, New: name == "", Base: f.Hash, Content: apiTemplate}
	if !p.New {
		n := d.Get("apis", name)
		if n == nil {
			u.notFound(w, r, s)
			return
		}
		out, err := yaml.Marshal(n)
		if err != nil {
			u.fail(w, "api", err)
			return
		}
		p.Content = string(out)
	}
	u.renderAPIEdit(w, r, s, http.StatusOK, p)
}

func (u *UI) renderAPIEdit(w http.ResponseWriter, r *http.Request, s *session, status int, p mcpEditPage) {
	title := "New API"
	if !p.New {
		title = p.Name
	}
	u.render(w, r, s, status, "api_edit", page{Title: title, Active: "apis", Data: p})
}

func (u *UI) apiSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	p := mcpEditPage{Name: name, New: name == "", Base: r.PostFormValue("base"),
		Content: strings.ReplaceAll(r.PostFormValue("content"), "\r\n", "\n")}
	if p.New {
		p.Name = strings.TrimSpace(r.PostFormValue("name"))
	}
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.renderAPIEdit(w, r, s, status, p)
	}
	change := func(d *configedit.Doc) error {
		if p.Name == "" {
			return errors.New("the API needs a name: lowercase letters, digits and -")
		}
		if p.New && d.Get("apis", p.Name) != nil {
			return fmt.Errorf("there already is an API %q", p.Name)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(p.Content), &doc); err != nil {
			return fmt.Errorf("the entry is not valid YAML: %w", err)
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return errors.New("the entry must be keys with values: url and the rest")
		}
		return d.Merge(doc.Content[0], "apis", p.Name)
	}
	action := map[bool]string{true: "api_create", false: "api_save"}[p.New]
	if u.editConfig(w, r, s, p.Base, change, action, "api "+p.Name, show) {
		u.redirect(w, r, "/apis/"+p.Name)
	}
}
