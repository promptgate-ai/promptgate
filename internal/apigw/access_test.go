// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestAccessLevels(t *testing.T) {
	var reader, writer string
	h := newHarness(t, func(_ *harness, c *config.Config) {
		a := c.APIs["echo"]
		a.Classify = []config.APIRule{{Method: "POST", Path: "/search", As: config.ClassRead}}
		c.APIs["echo"] = a
		var hash string
		reader, hash, _ = auth.Generate()
		c.Keys = append(c.Keys, config.Key{Name: "reader", Hash: hash, Access: map[string]config.AccessLevel{"*": config.AccessRead}})
		writer, hash, _ = auth.Generate()
		c.Keys = append(c.Keys, config.Key{Name: "writer", Hash: hash, Access: map[string]config.AccessLevel{"api:echo": config.AccessWrite}})
	})
	for _, tc := range []struct {
		method, path, key string
		status            int
	}{
		{"GET", "/api/echo/items", reader, 200},
		{"POST", "/api/echo/search", reader, 200}, // classified as read
		{"POST", "/api/echo/items", reader, 403},
		{"DELETE", "/api/echo/items/1", reader, 403},
		{"PATCH", "/api/echo/items/1", writer, 200},
		{"DELETE", "/api/echo/items/1", writer, 403},
		{"DELETE", "/api/echo/items/1", h.full, 200},
	} {
		before := len(h.received())
		r := h.do(tc.method, tc.path, tc.key, "")
		reached := len(h.received()) > before
		if r.status != tc.status || reached != (tc.status == 200) {
			t.Errorf("%s %s: %d %s (reached the API: %v)", tc.method, tc.path, r.status, r.body, reached)
		}
		if tc.status == 403 && (r.errType() != errForbidden || !strings.Contains(r.body, "access denied")) {
			t.Errorf("%s %s: %s", tc.method, tc.path, r.body)
		}
	}
	denied := 0
	for _, e := range h.logged() {
		if strings.HasPrefix(e.Guard, "access: blocked ") {
			denied++
		}
	}
	if denied != 3 {
		t.Errorf("%d denials logged, want 3", denied)
	}
}
