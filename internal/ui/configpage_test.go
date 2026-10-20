// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
)

// editorHarness has a config file, a check that refuses "bad:" and a
// counting reload.
func editorHarness(t *testing.T, content string) (*harness, string, *int) {
	t.Helper()
	h := newHarness(t, "")
	path := filepath.Join(t.TempDir(), "promptgate.yaml")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	reloads := 0
	h.u.opts.ConfigPath = path
	h.u.opts.CheckConfig = func(files config.Overlay) error {
		raw, ok := files[path]
		if !ok || len(files) != 1 {
			t.Errorf("checked %v", files)
		}
		if strings.Contains(string(raw), "bad:") {
			return errors.New("bad: is not a config key")
		}
		return nil
	}
	h.u.opts.Reload = func(context.Context) error { reloads++; return nil }
	return h, path, &reloads
}

var baseRe = regexp.MustCompile(`name="base" value="([^"]*)"`)

func TestConfigEditorSaves(t *testing.T) {
	h, path, reloads := editorHarness(t, "# my config\nserver:\n  listen: 127.0.0.1:7878   # here\n")
	c := h.signIn("admin", testPassword)
	res, body := h.do("GET", "/config", c, nil)
	if res.StatusCode != 200 || !strings.Contains(body, "# my config") || !strings.Contains(body, path) {
		t.Fatalf("editor: %d", res.StatusCode)
	}
	base := baseRe.FindStringSubmatch(body)[1]
	csrf := h.csrf(c)
	edited := "# my config\r\nserver:\r\n  listen: 0.0.0.0:7878   # here" // as a browser sends it

	res, body = h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {base}, "content": {edited}, "action": {"preview"}})
	if res.StatusCode != 200 || !strings.Contains(body, "The file is valid") || !strings.Contains(body, `class="line-ins"`) ||
		!strings.Contains(body, "0.0.0.0:7878") || *reloads != 0 {
		t.Fatalf("preview: %d %d", res.StatusCode, *reloads)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "127.0.0.1") {
		t.Fatal("a preview must not write")
	}

	res, _ = h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {base}, "content": {edited}, "action": {"save"}})
	if res.StatusCode != 303 || res.Header.Get("Location") != "/config?done=config" {
		t.Fatalf("save: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	got, _ := os.ReadFile(path)
	if string(got) != "# my config\nserver:\n  listen: 0.0.0.0:7878   # here\n" || *reloads != 1 {
		t.Errorf("written %q, reloads %d", got, *reloads)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 && filepath.Separator == '/' {
		t.Errorf("mode %v must be kept", fi.Mode())
	}
	backups, _ := filepath.Glob(filepath.Join(configedit.BackupDir(filepath.Dir(path)), "promptgate.yaml.*"))
	if len(backups) != 1 {
		t.Fatalf("backups %v", backups)
	}
	if b, _ := os.ReadFile(backups[0]); !strings.Contains(string(b), "127.0.0.1") {
		t.Error("the backup holds the previous version")
	}
	_, body = h.do("GET", "/config?done=config", c, nil)
	if !strings.Contains(body, "Earlier versions") || !strings.Contains(body, "Saved — the gateway runs the new config.") {
		t.Error("after save")
	}
	log, _ := h.acc.AuditLog(context.Background(), 1)
	if len(log) != 1 || log[0].Action != "config_write" || log[0].Detail != "promptgate.yaml: -1 +1 lines" {
		t.Errorf("audit %+v", log)
	}

	// Saving the same again changes nothing.
	base = baseRe.FindStringSubmatch(body)[1]
	res, _ = h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {base}, "content": {string(got)}, "action": {"save"}})
	if res.Header.Get("Location") != "/config?done=unchanged" || *reloads != 1 {
		t.Errorf("unchanged: %s", res.Header.Get("Location"))
	}
}

func TestConfigEditorRefuses(t *testing.T) {
	h, path, reloads := editorHarness(t, "a: 1\n")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/config", c, nil)
	base, csrf := baseRe.FindStringSubmatch(body)[1], h.csrf(c)

	res, body := h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {base}, "content": {"bad: 1\n"}, "action": {"save"}})
	if res.StatusCode != 422 || !strings.Contains(body, "bad: is not a config key") || !strings.Contains(body, "bad: 1") {
		t.Errorf("invalid: %d", res.StatusCode)
	}
	if res, _ := h.do("POST", "/config", c, url.Values{"base": {base}, "content": {"a: 2\n"}, "action": {"save"}}); res.StatusCode != 403 {
		t.Errorf("without CSRF: %d", res.StatusCode)
	}

	// Someone edits the file meanwhile.
	_ = os.WriteFile(path, []byte("a: 3\n"), 0o600)
	res, body = h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {base}, "content": {"a: 2\n"}, "action": {"save"}})
	if res.StatusCode != 409 || !strings.Contains(body, "was changed since you opened it") {
		t.Errorf("conflict: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(path); string(got) != "a: 3\n" || *reloads != 0 {
		t.Errorf("a conflict must not write: %q", got)
	}

	// A reload that fails after the write is reported.
	h.u.opts.Reload = func(context.Context) error { return errors.New("provider nope is unknown") }
	res, body = h.do("POST", "/config", c, url.Values{"csrf": {csrf}, "base": {configedit.Hash([]byte("a: 3\n"))}, "content": {"a: 4\n"}, "action": {"save"}})
	if res.StatusCode != 200 || !strings.Contains(body, "Saved, but the gateway could not load it") || !strings.Contains(body, "provider nope is unknown") {
		t.Errorf("reload failure: %d", res.StatusCode)
	}
}

func TestConfigEditorNewFileAndLineEndings(t *testing.T) {
	h, path, _ := editorHarness(t, "")
	c := h.signIn("admin", testPassword)
	_, body := h.do("GET", "/config", c, nil)
	if !strings.Contains(body, "There is no config file yet") || baseRe.FindStringSubmatch(body)[1] != "" {
		t.Fatal("new file")
	}
	res, _ := h.do("POST", "/config", c, url.Values{"csrf": {h.csrf(c)}, "base": {""}, "content": {"version: 1"}, "action": {"save"}})
	if got, _ := os.ReadFile(path); res.StatusCode != 303 || string(got) != "version: 1\n" {
		t.Errorf("created %q (%d)", got, res.StatusCode)
	}
	if lineEndings("a\r\nb", []byte("x\r\n")) == nil || string(lineEndings("a\r\nb", []byte("x\r\n"))) != "a\r\nb\r\n" {
		t.Error("a CRLF file keeps CRLF")
	}
}
