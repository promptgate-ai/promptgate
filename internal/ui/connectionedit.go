// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/oauth/presets"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// connectionEditPage is the connection editor: the YAML entry, and on
// a new one the presets to start from.
type connectionEditPage struct {
	mcpEditPage
	Presets  []presets.Preset
	Preset   string
	Redirect string
}

func (u *UI) connectionEdit(w http.ResponseWriter, r *http.Request, s *session) {
	name := r.PathValue("name")
	f, d, err := u.fileDoc()
	if err != nil {
		u.fail(w, "connection", err)
		return
	}
	preset := r.URL.Query().Get("preset")
	p := connectionEditPage{mcpEditPage: mcpEditPage{Name: name, New: name == "", Base: f.Hash, Content: connectionTemplate(preset)},
		Presets: presets.All(), Preset: preset, Redirect: u.opts.Snapshot().Config.OAuthRedirect()}
	if !p.New {
		n := d.Get("oauth", "connections", name)
		if n == nil {
			u.notFound(w, r, s)
			return
		}
		out, err := yaml.Marshal(n)
		if err != nil {
			u.fail(w, "connection", err)
			return
		}
		p.Content = string(out)
	}
	u.renderConnectionEdit(w, r, s, http.StatusOK, p)
}

func (u *UI) renderConnectionEdit(w http.ResponseWriter, r *http.Request, s *session, status int, p connectionEditPage) {
	title := "New connection"
	if !p.New {
		title = p.Name
	}
	u.render(w, r, s, status, "connection_edit", page{Title: title, Active: "connections", Data: p})
}

func (u *UI) connectionSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name := r.PathValue("name")
	p := connectionEditPage{mcpEditPage: mcpEditPage{Name: name, New: name == "", Base: r.PostFormValue("base"),
		Content: strings.ReplaceAll(r.PostFormValue("content"), "\r\n", "\n")}, Redirect: u.opts.Snapshot().Config.OAuthRedirect()}
	if p.New {
		p.Name, p.Presets = strings.TrimSpace(r.PostFormValue("name")), presets.All()
	}
	show := func(status int, msg string, diff []textdiff.Line, removed, added int, valid bool) {
		p.Error, p.Diff, p.Removed, p.Added, p.Valid = msg, diff, removed, added, valid
		u.renderConnectionEdit(w, r, s, status, p)
	}
	change := func(d *configedit.Doc) error {
		if p.Name == "" {
			return errors.New("the connection needs a name: lowercase letters, digits and -")
		}
		if p.New && d.Get("oauth", "connections", p.Name) != nil {
			return fmt.Errorf("there already is a connection %q", p.Name)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(p.Content), &doc); err != nil {
			return fmt.Errorf("the entry is not valid YAML: %w", err)
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			return errors.New("the entry must be keys with values: preset, client_id and the rest")
		}
		return d.Merge(doc.Content[0], "oauth", "connections", p.Name)
	}
	action := map[bool]string{true: "oauth_create", false: "oauth_save"}[p.New]
	if u.editConfig(w, r, s, p.Base, change, action, "oauth connection "+p.Name, show) {
		u.redirect(w, r, "/connections")
	}
}

// connectionDelete removes a connection from the config; its tokens
// stay until oauth prune or a disconnect.
func (u *UI) connectionDelete(w http.ResponseWriter, r *http.Request, s *session, name string) {
	f, d, err := u.fileDoc()
	if err == nil {
		d.Delete("oauth", "connections", name)
	}
	var raw []byte
	if err == nil {
		raw, err = d.Bytes()
	}
	if err != nil {
		u.fail(w, "connection delete", err)
		return
	}
	if msg, status := u.saveFile(r, s, f.Path, f.Hash, raw, "oauth_delete", name); msg != "" {
		http.Error(w, msg, status)
		return
	}
	u.redirect(w, r, "/connections?done=deleted")
}

func urlEscape(s string) string { return url.QueryEscape(s) }
