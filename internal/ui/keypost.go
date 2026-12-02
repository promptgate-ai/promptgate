// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// postedAccess reads the key form's access levels.
func postedAccess(r *http.Request) (map[string]config.AccessLevel, error) {
	var entries []string
	if l := r.PostFormValue("access"); l != "" && l != string(config.AccessFull) {
		entries = append(entries, "*="+l)
	}
	for _, e := range strings.Split(r.PostFormValue("access_more"), ",") {
		if e = strings.TrimSpace(e); e != "" {
			entries = append(entries, e)
		}
	}
	return config.ParseAccess(entries)
}

// postedMCP reads the key form's MCP servers and single tools.
func postedMCP(r *http.Request) []string {
	refs := slices.Clone(r.PostForm["mcp"])
	for _, t := range strings.Split(r.PostFormValue("mcp_tools"), ",") {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(refs, t) {
			refs = append(refs, t)
		}
	}
	return refs
}
