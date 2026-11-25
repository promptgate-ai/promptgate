// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package lists

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/promptgate-ai/promptgate/internal/configedit"
)

// Resolver turns a source into its entries.
type Resolver interface {
	Entries(s Source) ([]string, error)
}

// Local reads files directly and URLs from the copies a Fetcher keeps
// in Dir. A URL without a copy yet has no entries — an error only when
// the source is required.
type Local struct{ Dir string }

// Entries implements Resolver.
func (l Local) Entries(s Source) ([]string, error) {
	if s.File != "" {
		raw, err := os.ReadFile(s.File)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", s.File, err)
		}
		out, err := s.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", s.File, err)
		}
		return out, nil
	}
	raw, err := os.ReadFile(l.body(s))
	switch {
	case l.Dir != "" && err == nil:
		out, err := s.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("list %s: %w", s.Name(), err)
		}
		return out, nil
	case l.Dir != "" && !errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("list %s: %w", s.Name(), err)
	case s.Required:
		return nil, fmt.Errorf("list %s: not fetched yet (required)", s.Name())
	}
	return nil, nil
}

func (l Local) body(s Source) string { return filepath.Join(l.Dir, s.key()+".list") }
func (l Local) meta(s Source) string { return filepath.Join(l.Dir, s.key()+".json") }

// Meta is what the copy of a URL knows about its last fetch.
type Meta struct {
	URL          string    `json:"url"` // redacted
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	Fetched      time.Time `json:"fetched,omitzero"` // content last changed
	Checked      time.Time `json:"checked,omitzero"` // last successful request
	Entries      int       `json:"entries"`
	Error        string    `json:"error,omitempty"` // last failure, cleared by a success
	Failed       time.Time `json:"failed,omitzero"`
}

// Status reads what the copy of a URL knows; ok is false without one.
func (l Local) Status(s Source) (Meta, bool) {
	var m Meta
	raw, err := os.ReadFile(l.meta(s))
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	return m, true
}

func (l Local) writeMeta(s Source, m Meta) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(l.meta(s), raw)
}

// writeFile replaces path atomically, readable only by the owner: a
// list can hold internal names or networks.
func writeFile(path string, raw []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return configedit.WriteAtomic(path, raw, 0o600)
}
