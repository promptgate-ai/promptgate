// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// note is one release as promptgate.dev shows it (docs/releases.yaml).
type note struct {
	Version  string   `yaml:"version" json:"version"`
	Date     string   `yaml:"date" json:"date"`
	Headline string   `yaml:"headline,omitempty" json:"headline,omitempty"`
	Title    string   `yaml:"title" json:"title"`
	Items    []string `yaml:"items" json:"items"`
}

var (
	tagRe  = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// readNotes reads and checks docs/releases.yaml: newest first, every
// entry with a version, a date, a title and one to four points.
func readNotes(path string) ([]note, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var notes []note
	if err := yaml.Unmarshal(raw, &notes); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for i, n := range notes {
		switch {
		case !tagRe.MatchString(n.Version):
			return nil, fmt.Errorf("%s: entry %d: version %q is not vX.Y.Z", path, i+1, n.Version)
		case seen[n.Version]:
			return nil, fmt.Errorf("%s: %s is listed twice", path, n.Version)
		case !dateRe.MatchString(n.Date):
			return nil, fmt.Errorf("%s: %s: date %q is not YYYY-MM-DD", path, n.Version, n.Date)
		case strings.TrimSpace(n.Title) == "":
			return nil, fmt.Errorf("%s: %s has no title", path, n.Version)
		case len(n.Items) < 1 || len(n.Items) > 4:
			return nil, fmt.Errorf("%s: %s needs one to four items", path, n.Version)
		case i > 0 && n.Date > notes[i-1].Date:
			return nil, fmt.Errorf("%s: %s is newer than the entry above it — newest first", path, n.Version)
		}
		seen[n.Version] = true
	}
	return notes, nil
}

// writeNotes writes <out>/releases.json and returns the headline for
// tag: its own, else its title. A prerelease (v1.0.0-rc.1) needs no
// entry; a release does.
func writeNotes(path, out, tag string) (string, error) {
	notes, err := readNotes(path)
	if err != nil {
		return "", err
	}
	headline := ""
	for _, n := range notes {
		if n.Version == tag {
			headline = n.Headline
			if headline == "" {
				headline = n.Title
			}
		}
	}
	if headline == "" && !strings.Contains(tag, "-") {
		return "", fmt.Errorf("%s has no entry for %s — write it with the CHANGELOG", path, tag)
	}
	raw, err := json.MarshalIndent(notes, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", err
	}
	return headline, os.WriteFile(filepath.Join(out, "releases.json"), append(raw, '\n'), 0o644)
}
