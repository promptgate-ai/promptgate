// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package store

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
)

// private makes the database and its side files readable by their owner
// only: SQLite creates them with the umask (0644 as a rule), and the log
// holds who asked what. The main file is created 0600 before SQLite
// opens it, which then gives the WAL and shared-memory files the same
// mode; files from older versions are tightened. Windows keeps the
// user profile's ACL.
func private(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_ = f.Close()
	for _, name := range []string{path, path + "-wal", path + "-shm"} {
		st, err := os.Stat(name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if st.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(name, 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

// warnShared logs when others can look into the directory of the log:
// PromptGate doesn't change a directory it may share with other things.
func warnShared(path string, log *slog.Logger) {
	if runtime.GOOS == "windows" {
		return
	}
	dir := filepath.Dir(path)
	if st, err := os.Stat(dir); err == nil && st.Mode().Perm()&0o077 != 0 {
		log.Warn("other users can list the request log's directory — chmod 700 it", "dir", dir, "mode", st.Mode().Perm().String())
	}
}
