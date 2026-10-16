// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Replace swaps the executable at exe for bin. The new file is written
// next to the old one and renamed over it, so the swap is atomic on Unix;
// on Windows, where a running .exe can't be overwritten, the old binary is
// first moved aside (exe.old, removed on the next update).
func Replace(exe string, bin []byte, goos string) error {
	dir := filepath.Dir(exe)
	_ = os.Remove(exe + ".old") // leftover from a previous Windows update
	tmp, err := os.CreateTemp(dir, ".promptgate-update-*")
	if err != nil {
		return fmt.Errorf("update: cannot write to %s (%w) — re-run with sufficient permissions", dir, err)
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(bin); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if goos == "windows" {
		if err := os.Rename(exe, exe+".old"); err != nil {
			return err
		}
		if err := os.Rename(tmp.Name(), exe); err != nil {
			_ = os.Rename(exe+".old", exe) // roll back
			return err
		}
		return nil
	}
	return os.Rename(tmp.Name(), exe)
}

// ManagedBy reports the package manager that owns exe, if any; such
// installs must be upgraded through that manager, not replaced in place.
func ManagedBy(exe string) string {
	p := filepath.ToSlash(exe)
	switch {
	case strings.Contains(p, "/Cellar/") || strings.Contains(p, "/homebrew/") || strings.Contains(p, "/Caskroom/"):
		return "Homebrew (run: brew upgrade promptgate)"
	case strings.HasPrefix(p, "/usr/bin/"):
		return "your system package manager (apt / dnf / apk)"
	}
	return ""
}
