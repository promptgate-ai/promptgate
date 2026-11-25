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

// Options controls one Load call.
type Options struct {
	// Path is the config file. When Explicit is false a missing file is
	// fine and yields built-in defaults.
	Path     string
	Explicit bool
	// Getenv reads the environment; nil means os.Getenv.
	Getenv func(string) string
	// Flags are command-line overrides, highest precedence.
	Flags Overrides
	// Files overlay the disk: a file named here (by path) is read with
	// this content instead — nil means it doesn't exist — to check a
	// change to the config file or an endpoint file before it is
	// written.
	Files Overlay
}

// Overlay maps file paths to the content they are about to have; nil
// content means the file is about to be removed.
type Overlay map[string][]byte

// read returns a file's content, from the overlay if it names the file.
func (o Overlay) read(path string) ([]byte, error) {
	if raw, ok := o[filepath.Clean(path)]; ok {
		if raw == nil {
			return nil, fs.ErrNotExist
		}
		return raw, nil
	}
	return os.ReadFile(path)
}

// Source describes where the active config came from.
type Source struct {
	Path     string // file that was read, empty when none
	Loaded   bool   // false when only built-in defaults apply
	KeysPath string // resolved keys file (may not exist yet)
	// EndpointsPath is the resolved endpoints_dir (may not exist).
	EndpointsPath string
}

// Load resolves the effective config: built-in defaults, then the file,
// then environment variables, then flags. The result is validated.
func Load(opts Options) (*Config, Source, error) {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := &Config{}
	src := Source{}

	raw, err := opts.Files.read(opts.Path)
	switch {
	case err == nil:
		if err := decode(raw, getenv, cfg); err != nil {
			return nil, src, fmt.Errorf("%s: %w", opts.Path, err)
		}
		src = Source{Path: opts.Path, Loaded: true}
	case errors.Is(err, fs.ErrNotExist) && !opts.Explicit:
		// No file yet — built-in defaults apply, with the recommended
		// guardrails: a gateway started without setup still protects.
		if err := defaultGuardrails(getenv, cfg); err != nil {
			return nil, src, err
		}
	default:
		return nil, src, fmt.Errorf("read config: %w", err)
	}

	cfg.applyDefaults()
	FromEnv(getenv).apply(cfg)
	opts.Flags.apply(cfg)

	src.KeysPath = cfg.KeysPath(opts.Path)
	fileKeys, err := loadKeysFile(src.KeysPath, opts.Files)
	if err != nil {
		return nil, src, err
	}
	cfg.Keys = append(cfg.Keys, fileKeys...)
	src.EndpointsPath = cfg.EndpointsPath(opts.Path)
	fileEndpoints, err := loadEndpointsDir(src.EndpointsPath, getenv, opts.Files)
	if err != nil {
		return nil, src, err
	}
	if err := cfg.mergeEndpoints(src.EndpointsPath, fileEndpoints); err != nil {
		return nil, src, err
	}
	if err := cfg.resolveSchemaFiles(filepath.Dir(opts.Path)); err != nil {
		return nil, src, err
	}
	cfg.Guardrails.resolveListFiles(filepath.Dir(opts.Path))
	if err := cfg.Validate(); err != nil {
		return nil, src, err
	}
	return cfg, src, nil
}

// decode parses YAML strictly into out: unknown keys are errors, so
// typos never silently fall back to defaults.
func decode(raw []byte, getenv func(string) string, out any) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return err
	}
	if len(doc.Content) == 0 {
		return nil // empty file
	}
	if err := expandNode(&doc, getenv); err != nil {
		return err
	}
	expanded, err := yaml.Marshal(&doc)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(expanded))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}
