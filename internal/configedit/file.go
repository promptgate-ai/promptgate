// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package configedit changes PromptGate's YAML files from a program —
// the web UI — without surprising the people who also edit them by
// hand: a change is checked like `promptgate validate` before it is
// written, a file changed since it was read is never overwritten, the
// previous version is kept as a backup, and the write is atomic.
package configedit

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// File is a file as read for editing.
type File struct {
	Path string
	Raw  []byte
	// Hash identifies the content read; "" when the file doesn't exist.
	// A save must name it, so a change made meanwhile is noticed.
	Hash string
	Mode fs.FileMode
}

// Hash returns the identity of a file's content.
func Hash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// Read reads path; a missing file is an empty File.
func Read(path string) (*File, error) {
	f := &File{Path: path, Mode: 0o600}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return f, nil
	case err != nil:
		return nil, err
	}
	f.Raw, f.Hash = raw, Hash(raw)
	if fi, err := os.Stat(path); err == nil {
		f.Mode = fi.Mode().Perm()
	}
	return f, nil
}

// ErrConflict means the file changed since it was read.
var ErrConflict = errors.New("the file was changed since it was opened — reload it and apply your change again")

// InvalidError carries why a change was refused.
type InvalidError struct{ Err error }

func (e *InvalidError) Error() string { return e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// Writer saves files.
type Writer struct {
	// Check validates a file's would-be content as the gateway would
	// load it; nil checks nothing.
	Check func(path string, raw []byte) error
	// Apply makes the gateway use the written file, e.g. a reload; its
	// error is reported, the file stays written.
	Apply func() error
	// Backups is how many earlier versions are kept per file (default 20).
	Backups int
	Now     func() time.Time
}

// Result describes a save.
type Result struct {
	Unchanged bool
	Backup    string // where the previous version went; "" for a new file
	Diff      []textdiff.Line
	ApplyErr  error
}

// BackupDir holds earlier versions of the files in dir.
func BackupDir(dir string) string { return filepath.Join(dir, ".promptgate-backups") }

// Save replaces path with raw if it still has the content base named.
func (w *Writer) Save(path, base string, raw []byte) (Result, error) {
	cur, err := Read(path)
	if err != nil {
		return Result{}, err
	}
	if cur.Hash != base {
		return Result{}, ErrConflict
	}
	res := Result{Diff: textdiff.Lines(Lines(cur.Raw), Lines(raw))}
	if string(cur.Raw) == string(raw) {
		res.Unchanged = true
		return res, nil
	}
	if w.Check != nil {
		if err := w.Check(path, raw); err != nil {
			return Result{}, &InvalidError{err}
		}
	}
	if cur.Hash != "" {
		if res.Backup, err = w.backup(cur); err != nil {
			return Result{}, fmt.Errorf("backup: %w", err)
		}
	}
	if err := WriteAtomic(path, raw, cur.Mode); err != nil {
		return Result{}, err
	}
	if w.Apply != nil {
		res.ApplyErr = w.Apply()
	}
	return res, nil
}

// Remove deletes path if it still has the content base named — checked
// as if it were gone, kept as a backup.
func (w *Writer) Remove(path, base string) (Result, error) {
	cur, err := Read(path)
	if err != nil {
		return Result{}, err
	}
	if cur.Hash != base || base == "" {
		return Result{}, ErrConflict
	}
	if w.Check != nil {
		if err := w.Check(path, nil); err != nil {
			return Result{}, &InvalidError{err}
		}
	}
	res := Result{Diff: textdiff.Lines(Lines(cur.Raw), nil)}
	if res.Backup, err = w.backup(cur); err != nil {
		return Result{}, fmt.Errorf("backup: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return Result{}, err
	}
	if w.Apply != nil {
		res.ApplyErr = w.Apply()
	}
	return res, nil
}

// Lines splits a text into lines without their line breaks.
func Lines(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n"), "\n")
}

func (w *Writer) backup(cur *File) (string, error) {
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	dir := BackupDir(filepath.Dir(cur.Path))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	base := filepath.Base(cur.Path)
	name := filepath.Join(dir, base+"."+now().UTC().Format("20060102-150405.000"))
	if err := WriteAtomic(name, cur.Raw, 0o600); err != nil {
		return "", err
	}
	keep := w.Backups
	if keep <= 0 {
		keep = 20
	}
	old, _ := filepath.Glob(filepath.Join(dir, base+".*"))
	sort.Strings(old) // timestamps sort by time
	for _, f := range old[:max(0, len(old)-keep)] {
		_ = os.Remove(f)
	}
	return name, nil
}

// WriteAtomic writes a file so readers see the old or the new content,
// never a mix: a temp file in the same directory, synced, renamed.
func WriteAtomic(path string, raw []byte, mode fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
