// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package endpoint

import (
	"errors"
	"sort"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Set is the compiled endpoints of one config generation.
type Set struct {
	bySlug map[string]*Endpoint
	slugs  []string // sorted
}

// CompileAll compiles every endpoint and reports all errors at once.
// Routes read times of day and weekdays in loc (nil: UTC).
func CompileAll(cfg map[string]config.Endpoint, loc *time.Location) (*Set, error) {
	if loc == nil {
		loc = time.UTC
	}
	s := &Set{bySlug: make(map[string]*Endpoint, len(cfg))}
	for slug := range cfg {
		s.slugs = append(s.slugs, slug)
	}
	sort.Strings(s.slugs)
	var errs []error
	for _, slug := range s.slugs {
		e, err := Compile(slug, cfg[slug])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		e.loc = loc
		s.bySlug[slug] = e
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return s, nil
}

// Get returns the endpoint named slug, disabled ones included.
func (s *Set) Get(slug string) (*Endpoint, bool) {
	if s == nil {
		return nil, false
	}
	e, ok := s.bySlug[slug]
	return e, ok
}

// All returns the endpoints sorted by slug.
func (s *Set) All() []*Endpoint {
	if s == nil {
		return nil
	}
	out := make([]*Endpoint, len(s.slugs))
	for i, slug := range s.slugs {
		out[i] = s.bySlug[slug]
	}
	return out
}

// Len is the number of endpoints.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.slugs)
}
