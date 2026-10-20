// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// maxConfigBytes bounds what the editor accepts.
const maxConfigBytes = 1 << 20

// configPage is the editor's data.
type configPage struct {
	Path, Content, Base string
	Exists              bool
	Lines               int
	Error, Notice       string
	Conflict, Valid     bool
	Diff                []textdiff.Line
	Removed, Added      int
	Backups             []backupInfo
}

type backupInfo struct{ Name, Time string }

func (u *UI) configEditor(w http.ResponseWriter, r *http.Request, s *session) {
	f, err := configedit.Read(u.opts.ConfigPath)
	if err != nil {
		u.fail(w, "config read", err)
		return
	}
	p := u.configView(f, string(f.Raw), f.Hash)
	u.render(w, r, s, http.StatusOK, "config", page{Title: "Config", Active: "config", Data: p})
}

func (u *UI) configView(f *configedit.File, content, base string) *configPage {
	return &configPage{Path: f.Path, Content: content, Base: base, Exists: f.Hash != "",
		Lines: len(configedit.Lines([]byte(content))), Backups: u.backups(f.Path)}
}

// configSave previews or saves the edited file.
func (u *UI) configSave(w http.ResponseWriter, r *http.Request, s *session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxConfigBytes+64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "the file is too large (1 MB at most)", http.StatusRequestEntityTooLarge)
		return
	}
	cur, err := configedit.Read(u.opts.ConfigPath)
	if err != nil {
		u.fail(w, "config read", err)
		return
	}
	raw := lineEndings(r.PostFormValue("content"), cur.Raw)
	base := r.PostFormValue("base")
	p := u.configView(cur, string(raw), base)
	p.Diff = textdiff.Hunks(textdiff.Lines(configedit.Lines(cur.Raw), configedit.Lines(raw)), 3)
	p.Removed, p.Added = textdiff.Count(textdiff.Lines(configedit.Lines(cur.Raw), configedit.Lines(raw)))
	status := http.StatusOK
	answer := func() { u.render(w, r, s, status, "config", page{Title: "Config", Active: "config", Data: p}) }

	if r.PostFormValue("action") != "save" {
		if err := u.check(raw); err != nil {
			p.Error, status = err.Error(), http.StatusUnprocessableEntity
		} else {
			p.Valid = true
		}
		p.Conflict = base != cur.Hash
		answer()
		return
	}
	wr := &configedit.Writer{Check: u.checkFile, Now: u.opts.Now}
	if u.opts.Reload != nil {
		wr.Apply = func() error { return u.opts.Reload(r.Context()) }
	}
	res, err := wr.Save(u.opts.ConfigPath, base, raw)
	var invalid *configedit.InvalidError
	switch {
	case errors.Is(err, configedit.ErrConflict):
		p.Conflict, p.Error, status = true, err.Error(), http.StatusConflict
		answer()
		return
	case errors.As(err, &invalid):
		p.Error, status = invalid.Error(), http.StatusUnprocessableEntity
		answer()
		return
	case err != nil:
		u.opts.Log.Error("ui: config write failed", "path", u.opts.ConfigPath, "err", err)
		p.Error, status = "Could not write the file: "+err.Error(), http.StatusInternalServerError
		answer()
		return
	case res.Unchanged:
		u.redirect(w, r, "/config?done=unchanged")
		return
	}
	removed, added := textdiff.Count(res.Diff)
	u.audit(r, s.user, "config_write", fmt.Sprintf("%s: -%d +%d lines", filepath.Base(u.opts.ConfigPath), removed, added))
	if res.ApplyErr != nil {
		saved, _ := configedit.Read(u.opts.ConfigPath)
		p = u.configView(saved, string(saved.Raw), saved.Hash)
		p.Error = "Saved, but the gateway could not load it and keeps running the previous config: " + res.ApplyErr.Error()
		answer()
		return
	}
	u.redirect(w, r, "/config?done=config")
}

func (u *UI) check(raw []byte) error { return u.checkFile(u.opts.ConfigPath, raw) }

// checkFile validates the config as it would be with one file changed;
// nil raw checks it without the file.
func (u *UI) checkFile(path string, raw []byte) error {
	if u.opts.CheckConfig == nil {
		return nil
	}
	return u.opts.CheckConfig(config.Overlay{filepath.Clean(path): raw})
}

// lineEndings undoes the browser's CRLF line breaks unless the file
// uses them, and ends a non-empty text with a line break.
func lineEndings(content string, current []byte) []byte {
	b := []byte(strings.ReplaceAll(content, "\r\n", "\n"))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	if bytes.Contains(current, []byte("\r\n")) {
		b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
	}
	return b
}

// backups lists the kept versions of path, newest first.
func (u *UI) backups(path string) []backupInfo {
	names, _ := filepath.Glob(filepath.Join(configedit.BackupDir(filepath.Dir(path)), filepath.Base(path)+".*"))
	slices.Sort(names)
	slices.Reverse(names)
	var out []backupInfo
	for _, n := range names[:min(10, len(names))] {
		stamp := strings.TrimPrefix(filepath.Base(n), filepath.Base(path)+".")
		t, err := time.Parse("20060102-150405.000", stamp)
		label := stamp
		if err == nil {
			label = since(t, u.now())
		}
		if fi, err := os.Stat(n); err == nil {
			label += fmt.Sprintf(" · %s bytes", count(fi.Size()))
		}
		out = append(out, backupInfo{Name: n, Time: label})
	}
	return out
}
