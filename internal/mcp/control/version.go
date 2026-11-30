// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// Version names the state of every file the write tools change — the
// config, the keys file and the endpoint files — as one hash. The
// Management API sends it as ETag; a change sent with If-Match of an
// older version is refused, so two scripts can't overwrite each other's
// edits unseen.
func (c *Control) Version() (string, error) {
	cfg := c.o.Snapshot().Config
	files := []string{c.o.ConfigPath, cfg.KeysPath(c.o.ConfigPath)}
	dir := cfg.EndpointsPath(c.o.ConfigPath)
	for _, pattern := range []string{"*.yaml", "*.yml"} {
		m, _ := filepath.Glob(filepath.Join(dir, pattern))
		files = append(files, m...)
	}
	sort.Strings(files[2:])
	h := sha256.New()
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		sum := sha256.Sum256(raw) // a missing file hashes like an empty one: creating it changes the version
		h.Write([]byte(f))
		h.Write(sum[:])
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}
