// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Error types in {"error":{"type":…,"message":…}}.
const (
	errNotFound     = "not_found"
	errUnauthorized = "unauthorized"
	errForbidden    = "forbidden"
	errBadRequest   = "bad_request"
	errMethod       = "method_not_allowed"
	errTooLarge     = "request_too_large"
	errSSRF         = "destination_blocked"
	errUpstream     = "upstream_unreachable"
	errTimeout      = "upstream_timeout"
	errResponseSize = "response_too_large"
)

// fail answers with PromptGate's error shape. Upstream errors are never
// rewritten: an API's own 4xx and 5xx pass through as they are.
func fail(w http.ResponseWriter, status int, typ, format string, args ...any) {
	body, _ := json.Marshal(map[string]any{"error": map[string]string{"type": typ, "message": fmt.Sprintf(format, args...)}})
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
