// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

func (u *UI) endpointEdit(w http.ResponseWriter, r *http.Request, s *session) {
	f := epForm{New: true, Stream: ""}
	if name := r.PathValue("name"); name != "" {
		e, ok := u.lookupEndpoint(r)
		if !ok {
			u.notFound(w, r, s)
			return
		}
		loc := u.locate(name)
		file, err := configedit.Read(loc.File)
		if err != nil {
			u.fail(w, "endpoint read", err)
			return
		}
		d, err := configedit.Parse(file.Raw)
		if err != nil {
			u.fail(w, "endpoint read", err)
			return
		}
		f = formFromConfig(name, e.Config, d.Get(loc.Path...))
		f.Base = file.Hash
	}
	u.renderEdit(w, r, s, http.StatusOK, f)
}

func (u *UI) renderEdit(w http.ResponseWriter, r *http.Request, s *session, status int, f epForm) {
	snap := u.opts.Snapshot()
	f.Types = varTypes
	for n := range snap.Aliases {
		f.Models = append(f.Models, n)
	}
	slices.Sort(f.Models)
	if !f.New {
		loc := u.locate(f.Name)
		f.File, f.Inline = loc.File, loc.Inline
	} else if f.Name != "" {
		f.File = u.locate(f.Name).File
	}
	title := "New endpoint"
	if !f.New {
		title = "Edit " + f.Name
	}
	u.render(w, r, s, status, "endpoint_edit", page{Title: title, Active: "endpoints", Data: f})
}

// endpointSave previews or saves the editor.
func (u *UI) endpointSave(w http.ResponseWriter, r *http.Request, s *session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxConfigBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the form is too large", http.StatusRequestEntityTooLarge)
		return
	}
	f := parseForm(r.PostForm)
	f.New = r.PathValue("name") == ""
	if !f.New {
		f.Name = r.PathValue("name")
		if _, ok := u.lookupEndpoint(r); !ok {
			u.notFound(w, r, s)
			return
		}
	}
	fail := func(status int, msg string) { f.Error = msg; u.renderEdit(w, r, s, status, f) }
	if f.New {
		switch _, taken := u.opts.Snapshot().Endpoints.Get(f.Name); {
		case !config.ValidSlug(f.Name):
			fail(http.StatusUnprocessableEntity, "The name may use lowercase letters, digits, - and _ (it is part of the URL).")
			return
		case taken || exists(u.locate(f.Name).File):
			fail(http.StatusUnprocessableEntity, "An endpoint named "+f.Name+" exists already.")
			return
		}
	}
	m, err := f.mapping()
	if err != nil {
		fail(http.StatusUnprocessableEntity, err.Error())
		return
	}
	loc := u.locate(f.Name)
	raw, cur, err := u.mergeInto(loc, func(d *configedit.Doc) error {
		keepVariables(m, d.Get(append(loc.Path, "variables")...))
		return d.Merge(m, loc.Path...)
	})
	if err != nil {
		u.fail(w, "endpoint edit", err)
		return
	}
	if f.New {
		f.Base = cur.Hash // "" — the file must still not exist
	}
	all := textdiff.Lines(configedit.Lines(cur.Raw), configedit.Lines(raw))
	f.Diff = textdiff.Hunks(all, 3)
	f.Removed, f.Added = textdiff.Count(all)
	if r.PostFormValue("action") != "save" {
		if err := u.checkFile(loc.File, raw); err != nil {
			fail(http.StatusUnprocessableEntity, err.Error())
			return
		}
		f.Valid = true
		u.renderEdit(w, r, s, http.StatusOK, f)
		return
	}
	if msg, status := u.saveFile(r, s, loc.File, f.Base, raw, "endpoint_save", f.Name); msg != "" {
		fail(status, msg)
		return
	}
	u.redirect(w, r, "/endpoints/"+f.Name+"?done=endpoint")
}

// keepVariables puts the file's own variables node into m when it means
// the same as the form's — "type: string" written out or left away, flow
// or block style — so an untouched variables block stays as written.
func keepVariables(m, old *yaml.Node) {
	if old == nil {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value != "variables" {
			continue
		}
		var a, b map[string]config.Variable
		if old.Decode(&a) != nil || m.Content[i+1].Decode(&b) != nil {
			return
		}
		for _, vs := range []map[string]config.Variable{a, b} {
			for k, v := range vs {
				if v.Type == "" {
					v.Type = config.VarString
				}
				vs[k] = v
			}
		}
		if reflect.DeepEqual(a, b) {
			m.Content[i+1] = old
		}
	}
}

// mergeInto applies a change to the file holding an endpoint and returns
// the new content with the file as it was.
func (u *UI) mergeInto(loc epLocation, change func(*configedit.Doc) error) ([]byte, *configedit.File, error) {
	cur, err := configedit.Read(loc.File)
	if err != nil {
		return nil, nil, err
	}
	d, err := configedit.Parse(cur.Raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", loc.File, err)
	}
	if err := change(d); err != nil {
		return nil, nil, err
	}
	raw, err := d.Bytes()
	return raw, cur, err
}

// saveFile writes a file through the checked write path and audits it;
// it returns a message for the user when that failed.
func (u *UI) saveFile(r *http.Request, s *session, path, base string, raw []byte, action, detail string) (string, int) {
	wr := &configedit.Writer{Check: u.checkFile, Now: u.opts.Now}
	if u.opts.Reload != nil {
		wr.Apply = func() error { return u.opts.Reload(r.Context()) }
	}
	var res configedit.Result
	var err error
	if raw == nil {
		res, err = wr.Remove(path, base)
	} else {
		res, err = wr.Save(path, base, raw)
	}
	var invalid *configedit.InvalidError
	switch {
	case errors.Is(err, configedit.ErrConflict):
		return err.Error(), http.StatusConflict
	case errors.As(err, &invalid):
		return invalid.Error(), http.StatusUnprocessableEntity
	case err != nil:
		u.opts.Log.Error("ui: write failed", "path", path, "err", err)
		return "Could not write " + path + ": " + err.Error(), http.StatusInternalServerError
	case res.Unchanged:
		return "", 0
	}
	removed, added := textdiff.Count(res.Diff)
	u.audit(r, s.user, action, fmt.Sprintf("%s in %s: -%d +%d lines", detail, filepath.Base(path), removed, added))
	if res.ApplyErr != nil {
		return "Saved, but the gateway could not load it and keeps running the previous config: " + res.ApplyErr.Error(), http.StatusOK
	}
	return "", 0
}

// endpointAction disables, enables, deletes or restores an endpoint.
func (u *UI) endpointAction(w http.ResponseWriter, r *http.Request, s *session) {
	e, ok := u.lookupEndpoint(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	loc := u.locate(e.Slug)
	cur, err := configedit.Read(loc.File)
	if err != nil {
		u.fail(w, "endpoint", err)
		return
	}
	var raw []byte
	action, done := r.PathValue("action"), ""
	switch action {
	case "disable", "enable":
		raw, _, err = u.mergeInto(loc, func(d *configedit.Doc) error {
			if action == "enable" {
				d.Delete(append(loc.Path, "disabled")...)
				return nil
			}
			return d.Set(true, append(loc.Path, "disabled")...)
		})
		done = action + "d"
	case "delete":
		if loc.Inline {
			raw, _, err = u.mergeInto(loc, func(d *configedit.Doc) error { d.Delete(loc.Path...); return nil })
		}
		done = "deleted"
	case "restore":
		raw, err = u.restore(r, e.Slug, loc)
		done = "restored"
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		u.fail(w, "endpoint "+action, err)
		return
	}
	if msg, _ := u.saveFile(r, s, loc.File, cur.Hash, raw, "endpoint_"+action, e.Slug); msg != "" {
		p, perr := u.endpointData(r, e)
		if perr != nil {
			u.fail(w, "endpoint", perr)
			return
		}
		p.Notice = msg
		u.render(w, r, s, http.StatusUnprocessableEntity, "endpoint", page{Title: e.Slug, Active: "endpoints", Data: p})
		return
	}
	if action == "delete" {
		u.redirect(w, r, "/endpoints?done=deleted")
		return
	}
	u.redirect(w, r, "/endpoints/"+e.Slug+"?done="+done)
}

// restore writes a recorded version's definition back.
func (u *UI) restore(r *http.Request, name string, loc epLocation) ([]byte, error) {
	vs, err := u.opts.Requests.History(r.Context(), name)
	if err != nil {
		return nil, err
	}
	want := r.PostFormValue("version")
	i := slices.IndexFunc(vs, func(v store.Version) bool { return v.Version == want })
	if i < 0 {
		return nil, fmt.Errorf("no version %q of %s", want, name)
	}
	var def config.Endpoint
	if err := json.Unmarshal(vs[i].Config, &def); err != nil {
		return nil, err
	}
	m, err := configedit.Node(def)
	if err != nil {
		return nil, err
	}
	raw, _, err := u.mergeInto(loc, func(d *configedit.Doc) error { return d.Merge(m, loc.Path...) })
	return raw, err
}
