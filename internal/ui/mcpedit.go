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

// mcpTemplate starts a new server entry.
const mcpTemplate = `# A remote server:
url: https://example.com/mcp
headers:
  Authorization: Bearer ${EXAMPLE_TOKEN}
# … or a local program instead of url:
# command: npx
# args: [-y, "@modelcontextprotocol/server-filesystem", /srv/docs]
# env: { API_KEY: "${EXAMPLE_KEY}" }
# timeout: 60s
# tools: { deny: [delete_*] }
`

type mcpEditPage struct {
	Name, Content, Base, Error string
	New, Valid                 bool
	Diff                       []textdiff.Line
	Removed, Added             int
}

func (u *UI) mcpEdit(w http.ResponseWriter, r *http.Request, s *session) {
	name := r.PathValue("name")
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "mcp", err)
		return
	}
	p := mcpEditPage{Name: name, New: name == "", Base: f.Hash, Content: mcpTemplate}
	if !p.New {
		n := d.Get("mcp", "servers", name)
		if n == nil {
			u.notFound(w, r, s)
			return
		}
		out, err := yaml.Marshal(n)
		if err != nil {
			u.fail(w, "mcp", err)
			return
		}
		p.Content = string(out)
	}
	u.renderMCPEdit(w, r, s, http.StatusOK, p)
}

func (u *UI) renderMCPEdit(w http.ResponseWriter, r *http.Request, s *session, status int, p mcpEditPage) {
	title := "New MCP server"
	if !p.New {
		title = p.Name
	}
	u.render(w, r, s, status, "mcp_edit", page{Title: title, Active: "mcp", Data: p})
}

func (u *UI) mcpSave(w http.ResponseWriter, r *http.Request, s *session) {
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
		u.renderMCPEdit(w, r, s, status, p)
	}
	change := func(d *configedit.Doc) error {
		if p.Name == "" {
			return errors.New("the server needs a name: lowercase letters, digits and -")
		}
		if p.New && d.Get("mcp", "servers", p.Name) != nil {
			return fmt.Errorf("there already is a server %q", p.Name)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(p.Content), &doc); err != nil {
			return fmt.Errorf("the entry is not valid YAML: %w", err)
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return errors.New("the entry must be keys with values: url or command, and the rest")
		}
		return d.Merge(doc.Content[0], "mcp", "servers", p.Name)
	}
	action := map[bool]string{true: "mcp_create", false: "mcp_save"}[p.New]
	if u.editConfig(w, r, s, p.Base, change, action, "mcp server "+p.Name, show) {
		u.redirect(w, r, "/mcp/"+p.Name)
	}
}
