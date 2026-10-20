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
	return loadEndpointsDir(dir, getenv, nil)
}

func loadEndpointsDir(dir string, getenv func(string) string, files Overlay) (map[string]Endpoint, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read endpoints_dir: %w", err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			names[e.Name()] = true
		}
	}
	for p := range files { // files about to be created
		if filepath.Dir(p) == filepath.Clean(dir) {
			names[filepath.Base(p)] = true
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	out := map[string]Endpoint{}
	for _, name := range sorted {
		slug, ok := endpointFile(name)
		if !ok {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := files.read(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue // about to be removed
		}
		if err != nil {
			return nil, err
		}
		if _, dup := out[slug]; dup {
			return nil, fmt.Errorf("%s: endpoint %q is defined by both %s.yaml and %s.yml", dir, slug, slug, slug)
		}
		var ep Endpoint
		if err := decode(raw, getenv, &ep); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out[slug] = ep
	}
	return out, nil
}

// endpointFile returns the slug of an endpoint file name.
func endpointFile(name string) (string, bool) {
	if strings.HasPrefix(name, ".") {
		return "", false
	}
	ext := filepath.Ext(name)
	if ext != ".yaml" && ext != ".yml" {
		return "", false
	}
	return strings.TrimSuffix(name, ext), true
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
