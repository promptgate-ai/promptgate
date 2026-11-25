// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package lists reads the entries guardrails take from outside the
// config: a text file with one entry per line, or a URL that PromptGate
// fetches in the background and keeps a copy of.
package lists

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// Formats of a list.
const (
	FormatLines = "lines" // one entry per line; # starts a comment
	FormatJSON  = "json"  // an array of strings, or one under field
)

// DefaultRefresh is how often a URL is fetched again.
const DefaultRefresh = 15 * time.Minute

// MinRefresh keeps a typo like "1s" from hammering a server.
const MinRefresh = 30 * time.Second

// Source is one entry of a guard's lists: setting.
type Source struct {
	File     string            `yaml:"file"`
	URL      string            `yaml:"url"`
	Headers  map[string]string `yaml:"headers"`
	Refresh  config.Duration   `yaml:"refresh"`
	Format   string            `yaml:"format"`
	Field    string            `yaml:"field"`    // json: dotted path to the array
	Into     string            `yaml:"into"`     // the guard setting the entries extend
	Kind     string            `yaml:"kind"`     // reported kind, for guards that report one
	Required bool              `yaml:"required"` // url: no copy yet fails the load
}

// Decode reads one lists: item strictly; unknown fields are errors.
func Decode(item any) (Source, error) {
	var s Source
	raw, err := yaml.Marshal(item)
	if err != nil {
		return s, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&s); err != nil {
		return s, err
	}
	return s, s.check()
}

func (s *Source) check() error {
	switch {
	case (s.File == "") == (s.URL == ""):
		return errors.New("set file or url")
	case s.File != "" && (len(s.Headers) > 0 || s.Refresh != 0 || s.Required):
		return errors.New("headers, refresh and required are for url")
	}
	if s.URL != "" {
		u, err := url.Parse(s.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return fmt.Errorf("url %q: want http:// or https://", Redact(s.URL))
		}
		if s.Refresh == 0 {
			s.Refresh = config.Duration(DefaultRefresh)
		}
		if time.Duration(s.Refresh) < MinRefresh {
			return fmt.Errorf("refresh %s: at least %s", time.Duration(s.Refresh), MinRefresh)
		}
	}
	switch s.Format {
	case "":
		s.Format = FormatLines
		if strings.HasSuffix(strings.ToLower(s.File), ".json") {
			s.Format = FormatJSON
		}
	case FormatLines, FormatJSON:
	default:
		return fmt.Errorf("format %q: use lines or json", s.Format)
	}
	if s.Field != "" && s.Format != FormatJSON {
		return errors.New("field needs format: json")
	}
	return nil
}

// Name is how logs, events and the CLI show the source: the file, or
// the URL without query and credentials, which often hold a token.
func (s Source) Name() string {
	if s.File != "" {
		return s.File
	}
	return Redact(s.URL)
}

// Redact drops user info, query and fragment from a URL.
func Redact(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "(invalid url)"
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// key names a URL's copy on disk: the same URL with other headers may
// answer differently.
func (s Source) key() string {
	h := sha256.New()
	h.Write([]byte(s.URL))
	names := make([]string, 0, len(s.Headers))
	for n := range s.Headers {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		fmt.Fprintf(h, "\n%s: %s", strings.ToLower(n), s.Headers[n])
	}
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// Parse reads a list's entries in the source's format.
func (s Source) Parse(raw []byte) ([]string, error) {
	if s.Format == FormatJSON {
		return parseJSON(raw, s.Field)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out, nil
}

func parseJSON(raw []byte, field string) ([]string, error) {
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("not JSON: %w", err)
	}
	if field != "" {
		for _, part := range strings.Split(field, ".") {
			obj, ok := doc.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("field %s: %q is not inside an object", field, part)
			}
			if doc, ok = obj[part]; !ok {
				return nil, fmt.Errorf("field %s: no %q", field, part)
			}
		}
	}
	arr, ok := doc.([]any)
	if !ok {
		return nil, errors.New("want an array of strings (field names one inside an object)")
	}
	out := make([]string, 0, len(arr))
	for i, v := range arr {
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("entry %d is not a string", i)
		}
		if str = strings.TrimSpace(str); str != "" {
			out = append(out, str)
		}
	}
	return out, nil
}
