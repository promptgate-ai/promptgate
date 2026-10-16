// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package version exposes build metadata stamped in by the release build:
//
//	go build -ldflags "-X github.com/promptgate-ai/promptgate/internal/version.Version=1.2.3 ..."
package version

import (
	"fmt"
	"runtime"
)

// Build metadata; overwritten via -ldflags at release time.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// Info is the structured form of the build metadata.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

// Get returns the current build metadata.
func Get() Info {
	return Info{
		Version: Version, Commit: Commit, Date: Date,
		Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
	}
}

// String renders the one-line form printed by `promptgate version`.
func (i Info) String() string {
	return fmt.Sprintf("promptgate %s (commit %s, built %s, %s, %s/%s)",
		i.Version, i.Commit, i.Date, i.Go, i.OS, i.Arch)
}
