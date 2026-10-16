// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package paths resolves the per-OS default locations of the config file
// and the data directory:
//
//	Linux / macOS  $XDG_CONFIG_HOME/promptgate (~/.config/promptgate)
//	               $XDG_DATA_HOME/promptgate   (~/.local/share/promptgate)
//	Windows        %APPDATA%\promptgate, %LOCALAPPDATA%\promptgate
//
// PROMPTGATE_CONFIG and PROMPTGATE_DATA_DIR override both.
package paths

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
)

const (
	appDir     = "promptgate"
	configFile = "promptgate.yaml"

	// EnvConfig overrides the config file path.
	EnvConfig = "PROMPTGATE_CONFIG"
	// EnvDataDir overrides the data directory.
	EnvDataDir = "PROMPTGATE_DATA_DIR"
)

// Resolver computes default locations. Its fields are injectable so the
// rules for every OS can be tested on any host.
type Resolver struct {
	GOOS   string
	Getenv func(string) string
	Home   func() (string, error)
}

// Default returns a Resolver for the running process.
func Default() Resolver {
	return Resolver{GOOS: runtime.GOOS, Getenv: os.Getenv, Home: os.UserHomeDir}
}

// ConfigFile returns the path of the config file.
func (r Resolver) ConfigFile() (string, error) {
	if p := r.Getenv(EnvConfig); p != "" {
		return p, nil
	}
	dir, err := r.base("APPDATA", "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return "", err
	}
	return r.join(dir, appDir, configFile), nil
}

// DataDir returns the directory for the database and journal files.
func (r Resolver) DataDir() (string, error) {
	if p := r.Getenv(EnvDataDir); p != "" {
		return p, nil
	}
	dir, err := r.base("LOCALAPPDATA", "XDG_DATA_HOME", filepath.Join(".local", "share"))
	if err != nil {
		return "", err
	}
	return r.join(dir, appDir), nil
}

// base picks the OS-specific root: winVar on Windows, otherwise xdgVar
// with a fallback below the home directory.
func (r Resolver) base(winVar, xdgVar, homeRel string) (string, error) {
	if r.GOOS == "windows" {
		if v := r.Getenv(winVar); v != "" {
			return v, nil
		}
		return "", errors.New("paths: %" + winVar + "% is not set")
	}
	if v := r.Getenv(xdgVar); v != "" && path.IsAbs(v) { // XDG requires absolute paths
		return v, nil
	}
	home, err := r.Home()
	if err != nil {
		return "", err
	}
	return r.join(home, homeRel), nil
}

// join uses the separator of the target OS, not the host OS.
func (r Resolver) join(elem ...string) string {
	if r.GOOS != "windows" {
		return filepath.ToSlash(filepath.Join(elem...))
	}
	out := elem[0]
	for _, e := range elem[1:] {
		out += `\` + e
	}
	return out
}
