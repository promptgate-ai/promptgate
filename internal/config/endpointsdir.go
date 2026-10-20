// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// EndpointsPath resolves endpoints_dir like auth.keys_file: "default" is
// endpoints/ next to the config file, relative paths are relative to
// the config file's directory.
func (c *Config) EndpointsPath(configPath string) string {
	dir := filepath.Dir(configPath)
	switch p := c.EndpointsDir; {
	case p == "" || p == DefaultEndpointsDir:
		return filepath.Join(dir, "endpoints")
	case filepath.IsAbs(p):
		return p
	default:
		return filepath.Join(dir, p)
	}
}

// LoadEndpointsDir reads one endpoint per <slug>.yaml (or .yml) file.
// A missing directory yields none. Files are read like the config:
// strictly, with ${ENV} references expanded.
func LoadEndpointsDir(dir string, getenv func(string) string) (map[string]Endpoint, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read endpoints_dir: %w", err)
	}
	out := map[string]Endpoint{}
	for _, e := range entries {
		slug, ok := endpointFile(e)
		if !ok {
			continue
		}
		if _, dup := out[slug]; dup {
			return nil, fmt.Errorf("%s: endpoint %q is defined by both %s.yaml and %s.yml", dir, slug, slug, slug)
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var ep Endpoint
		if err := decode(raw, getenv, &ep); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out[slug] = ep
	}
	return out, nil
}

func endpointFile(e fs.DirEntry) (string, bool) {
	if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
		return "", false
	}
	ext := filepath.Ext(e.Name())
	if ext != ".yaml" && ext != ".yml" {
		return "", false
	}
	return strings.TrimSuffix(e.Name(), ext), true
}

// mergeEndpoints adds the directory's endpoints to the inline ones; a
// name defined in both places is an error, never a silent override.
func (c *Config) mergeEndpoints(dir string, fromDir map[string]Endpoint) error {
	if len(fromDir) == 0 {
		return nil
	}
	if c.Endpoints == nil {
		c.Endpoints = make(map[string]Endpoint, len(fromDir))
	}
	var dups []string
	for slug, ep := range fromDir {
		if _, ok := c.Endpoints[slug]; ok {
			dups = append(dups, slug)
			continue
		}
		c.Endpoints[slug] = ep
	}
	if len(dups) > 0 {
		sort.Strings(dups)
		return fmt.Errorf("endpoints %s are defined both in the config and in %s", strings.Join(dups, ", "), dir)
	}
	return nil
}
