// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// keysDoc is the on-disk shape of the keys file.
type keysDoc struct {
	Keys []Key `yaml:"keys"`
}

// KeysPath resolves auth.keys_file: "default" is keys.yaml next to the
// config file; relative paths are relative to the config file's directory.
func (c *Config) KeysPath(configPath string) string {
	dir := filepath.Dir(configPath)
	switch p := c.Auth.KeysFile; {
	case p == "" || p == DefaultKeysFile:
		return filepath.Join(dir, "keys.yaml")
	case filepath.IsAbs(p):
		return p
	default:
		return filepath.Join(dir, p)
	}
}

// LoadKeysFile reads a keys file. A missing file yields no keys.
func LoadKeysFile(path string) ([]Key, error) { return loadKeysFile(path, nil) }

func loadKeysFile(path string, files Overlay) ([]Key, error) {
	raw, err := files.read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read keys: %w", err)
	}
	keys, err := ParseKeysFile(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return keys, nil
}

// ParseKeysFile reads the content of a keys file, strictly.
func ParseKeysFile(raw []byte) ([]Key, error) {
	var doc keysDoc
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return doc.Keys, nil
}

// SaveKeysFile writes keys atomically (temp file + rename) with 0600
// permissions, so a crash never leaves a half-written file.
func SaveKeysFile(path string, keys []Key) error {
	body, err := KeysFileBytes(keys)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".keys-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil && !errors.Is(err, errors.ErrUnsupported) {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// KeysFileBytes renders a keys file.
func KeysFileBytes(keys []Key) ([]byte, error) {
	body, err := yaml.Marshal(keysDoc{Keys: keys})
	if err != nil {
		return nil, err
	}
	return append([]byte("# Managed by `promptgate keys` and the web UI. Only SHA-256 hashes are stored.\n"), body...), nil
}
