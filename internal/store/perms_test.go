// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestLogIsPrivate: the database and its side files are the owner's
// only, also when an older version left them readable; a shared
// directory is reported, not changed.
func TestLogIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps the profile's ACL")
	}
	dir := filepath.Join(t.TempDir(), "shared")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.Chmod(dir, 0o755)
	path := filepath.Join(dir, "promptgate.db")
	_ = os.WriteFile(path, nil, 0o644) // as SQLite created it before v0.10
	_ = os.Chmod(path, 0o644)
	var logs bytes.Buffer
	w, err := Open(path, Options{Log: slog.New(slog.NewTextHandler(&logs, nil))})
	if err != nil {
		t.Fatal(err)
	}
	w.Observe(ev("openai", "m", 200, time.Millisecond, 1, 1))
	_ = w.Close()
	w, _ = Open(path, Options{}) // the WAL exists while it is open
	defer w.Close()
	for _, f := range []string{path, path + "-wal", path + "-shm"} {
		if st, err := os.Stat(f); err == nil && st.Mode().Perm() != 0o600 {
			t.Errorf("%s is %v", filepath.Base(f), st.Mode().Perm())
		}
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o755 || !strings.Contains(logs.String(), "chmod 700") {
		t.Errorf("directory %v, log: %s", st.Mode().Perm(), logs.String())
	}
}
