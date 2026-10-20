// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package configedit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pg.yaml")
	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	applied := 0
	w := &Writer{Backups: 2, Now: func() time.Time { now = now.Add(time.Second); return now },
		Apply: func() error { applied++; return nil },
		Check: func(_ string, raw []byte) error {
			if string(raw) == "bad\n" {
				return errors.New("nope")
			}
			return nil
		}}

	f, _ := Read(path)
	if f.Hash != "" || f.Raw != nil {
		t.Fatalf("missing file: %+v", f)
	}
	res, err := w.Save(path, "", []byte("v: 1\n"))
	if err != nil || res.Backup != "" || applied != 1 {
		t.Fatalf("create: %+v %v", res, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 && filepath.Separator == '/' {
		t.Errorf("new files are private: %v", fi.Mode())
	}
	for i := 2; i <= 5; i++ {
		cur, _ := Read(path)
		if _, err := w.Save(path, cur.Hash, []byte("v: "+string(rune('0'+i))+"\n")); err != nil {
			t.Fatal(err)
		}
	}
	backups, _ := filepath.Glob(filepath.Join(BackupDir(dir), "pg.yaml.*"))
	if len(backups) != 2 {
		t.Fatalf("kept %d backups: %v", len(backups), backups)
	}
	if b, _ := os.ReadFile(backups[1]); string(b) != "v: 4\n" {
		t.Errorf("newest backup %q", b)
	}

	cur, _ := Read(path)
	if _, err := w.Save(path, "stale", []byte("v: 9\n")); !errors.Is(err, ErrConflict) {
		t.Errorf("conflict: %v", err)
	}
	var invalid *InvalidError
	if _, err := w.Save(path, cur.Hash, []byte("bad\n")); !errors.As(err, &invalid) || invalid.Unwrap().Error() != "nope" {
		t.Errorf("invalid: %v", err)
	}
	if res, err := w.Save(path, cur.Hash, cur.Raw); err != nil || !res.Unchanged {
		t.Errorf("unchanged: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(path); string(got) != "v: 5\n" || applied != 5 {
		t.Errorf("file %q applied %d", got, applied)
	}
	w.Apply = func() error { return errors.New("reload failed") }
	if res, err := w.Save(path, cur.Hash, []byte("v: 6\n")); err != nil || res.ApplyErr == nil {
		t.Errorf("apply error: %+v %v", res, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".pg.yaml.tmp-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestWriteAtomicFails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, nil, 0o600)
	if err := WriteAtomic(filepath.Join(file, "sub", "x.yaml"), []byte("x"), 0o600); err == nil {
		t.Error("a path below a file must fail")
	}
}

func TestLines(t *testing.T) {
	if l := Lines(nil); l != nil {
		t.Error("nil")
	}
	if l := Lines([]byte("a\r\nb\n")); len(l) != 2 || l[0] != "a" || l[1] != "b" {
		t.Errorf("%q", l)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "chat.yaml")
	_ = os.WriteFile(path, []byte("model: m\n"), 0o600)
	refuse := true
	w := &Writer{Check: func(p string, raw []byte) error {
		if p != path || raw != nil {
			t.Errorf("check %s %q", p, raw)
		}
		if refuse {
			return errors.New("a key needs it")
		}
		return nil
	}}
	cur, _ := Read(path)
	var invalid *InvalidError
	if _, err := w.Remove(path, cur.Hash); !errors.As(err, &invalid) {
		t.Errorf("refused: %v", err)
	}
	if _, err := w.Remove(path, "stale"); !errors.Is(err, ErrConflict) {
		t.Errorf("conflict: %v", err)
	}
	refuse = false
	res, err := w.Remove(path, cur.Hash)
	if err != nil || res.Backup == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("still there")
	}
	if b, _ := os.ReadFile(res.Backup); string(b) != "model: m\n" {
		t.Errorf("backup %q", b)
	}
	if _, err := w.Remove(path, ""); !errors.Is(err, ErrConflict) {
		t.Error("removing a missing file is a conflict")
	}
}
