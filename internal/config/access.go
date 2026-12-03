// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"path"
	"strings"
)

// AccessLevel is what a key may do with an MCP server's tools or an
// API: read, write, or full (delete too). Unset is full.
type AccessLevel string

// Access levels.
const (
	AccessRead  AccessLevel = "read"
	AccessWrite AccessLevel = "write"
	AccessFull  AccessLevel = "full"
)

// AccessClass is what one call does: reads, writes or deletes.
type AccessClass string

// Access classes.
const (
	ClassRead   AccessClass = "read"
	ClassWrite  AccessClass = "write"
	ClassDelete AccessClass = "delete"
)

// Validate reports a level other than read, write, full or unset.
func (l AccessLevel) Validate() error {
	switch l {
	case "", AccessRead, AccessWrite, AccessFull:
		return nil
	}
	return fmt.Errorf("%q is not one of read, write, full", l)
}

// Permits reports whether the level allows a call of class c.
func (l AccessLevel) Permits(c AccessClass) bool {
	switch l {
	case AccessRead:
		return c == ClassRead
	case AccessWrite:
		return c == ClassRead || c == ClassWrite
	}
	return true
}

// Validate reports a class other than read, write or delete.
func (c AccessClass) Validate() error {
	switch c {
	case ClassRead, ClassWrite, ClassDelete:
		return nil
	}
	return fmt.Errorf("%q is not one of read, write, delete", c)
}

// checkAccessRef checks what a key's access entry is for: "*", an MCP
// server ("mcp:github") or one of its tools
// ("mcp:github/merge_pull_request"), or an API ("api:crm").
func checkAccessRef(ref string) error {
	if ref == "*" {
		return nil
	}
	if rest, ok := strings.CutPrefix(ref, "mcp:"); ok {
		server, tool, hasTool := strings.Cut(rest, "/")
		if server != "" && (!hasTool || tool != "") {
			return nil
		}
	}
	if rest, ok := strings.CutPrefix(ref, "api:"); ok && rest != "" && !strings.Contains(rest, "/") {
		return nil
	}
	return fmt.Errorf("%q is not *, mcp:<server>, mcp:<server>/<tool> or api:<name>", ref)
}

func validateAccess(access map[string]AccessLevel) error {
	for _, ref := range sortedKeys(access) {
		if err := checkAccessRef(ref); err != nil {
			return err
		}
		if err := access[ref].Validate(); err != nil {
			return fmt.Errorf("%s: %w", ref, err)
		}
	}
	return nil
}

// APIRule classifies the calls of an API that match it, overriding the
// method's class: a search sent as POST reads.
type APIRule struct {
	Method string      `yaml:"method,omitempty" json:"method,omitempty"` // empty: any
	Path   string      `yaml:"path" json:"path"`                         // path.Match pattern
	As     AccessClass `yaml:"as" json:"as"`
}

// Class is what a call to the API does: the first matching rule's
// class, else GET, HEAD and OPTIONS read, DELETE deletes and every
// other method writes.
func (a API) Class(method, p string) AccessClass {
	for _, r := range a.Classify {
		if ok, _ := path.Match(r.Path, p); ok && (r.Method == "" || strings.EqualFold(r.Method, method)) {
			return r.As
		}
	}
	switch strings.ToUpper(method) {
	case "GET", "HEAD", "OPTIONS":
		return ClassRead
	case "DELETE":
		return ClassDelete
	}
	return ClassWrite
}

func validateAPIRules(rules []APIRule) error {
	for i, r := range rules {
		if _, err := path.Match(r.Path, ""); err != nil || !strings.HasPrefix(r.Path, "/") {
			return fmt.Errorf("classify[%d]: path %q is not a pattern starting with /", i, r.Path)
		}
		if err := r.As.Validate(); err != nil {
			return fmt.Errorf("classify[%d]: as: %w", i, err)
		}
	}
	return nil
}

// ParseAccess reads "ref=level" entries ("*=read", "mcp:github=write")
// into an access map; nil for none.
func ParseAccess(entries []string) (map[string]AccessLevel, error) {
	var out map[string]AccessLevel
	for _, e := range entries {
		ref, level, ok := strings.Cut(strings.TrimSpace(e), "=")
		ref, level = strings.TrimSpace(ref), strings.TrimSpace(level)
		if !ok || ref == "" || level == "" {
			return nil, fmt.Errorf("%q: write ref=level, e.g. \"*=read\" or \"mcp:github=write\"", e)
		}
		if err := AccessLevel(level).Validate(); err != nil {
			return nil, fmt.Errorf("%q: level must be read, write or full", e)
		}
		if out == nil {
			out = map[string]AccessLevel{}
		}
		out[ref] = AccessLevel(level)
	}
	return out, nil
}

// AccessEntries writes an access map as sorted "ref=level" entries.
func AccessEntries(access map[string]AccessLevel) []string {
	out := make([]string, 0, len(access))
	for _, ref := range sortedKeys(access) {
		out = append(out, ref+"="+string(access[ref]))
	}
	return out
}

// ApproveOff turns approvals off, like leaving approve unset.
const ApproveOff AccessClass = "off"

// ValidateApprove reports an approve setting other than write, delete,
// off or unset.
func (c AccessClass) ValidateApprove() error {
	switch c {
	case "", ApproveOff, ClassWrite, ClassDelete:
		return nil
	}
	return fmt.Errorf("%q is not one of write, delete, off", c)
}

// Needs reports whether a call of class c waits for a person's yes under
// the approve setting a: write holds writes and deletes, delete only
// deletes.
func (a AccessClass) Needs(c AccessClass) bool {
	switch a {
	case ClassWrite:
		return c == ClassWrite || c == ClassDelete
	case ClassDelete:
		return c == ClassDelete
	}
	return false
}

// ControlLevel is what a key may do with PromptGate's own tools.
type ControlLevel string

// Control levels; "" is none.
const (
	ControlNone  ControlLevel = "none"
	ControlRead  ControlLevel = "read"
	ControlWrite ControlLevel = "write"
)

// Validate reports a level other than none, read, write or unset.
func (l ControlLevel) Validate() error {
	switch l {
	case "", ControlNone, ControlRead, ControlWrite:
		return nil
	}
	return fmt.Errorf("%q is not one of none, read, write", l)
}

// Reads reports whether the level allows the read tools.
func (l ControlLevel) Reads() bool { return l == ControlRead || l == ControlWrite }

// Writes reports whether the level allows the write tools.
func (l ControlLevel) Writes() bool { return l == ControlWrite }
