// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package evals

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// Replay rebuilds a logged request for sending again: the route it
// took and its body as the provider got it, aimed at the provider and
// model that answered — or at model — and never streamed.
func Replay(row store.Row, body []byte, model string) (path string, out []byte, err error) {
	switch row.Surface {
	case "mcp":
		return "", nil, fmt.Errorf("request #%d went through the MCP gateway (%s %s/%s); only model requests can be replayed", row.ID, row.Route, row.Provider, row.Model)
	case "api":
		return "", nil, fmt.Errorf("request #%d went through the API Gateway (%s %s%s); only model requests can be replayed", row.ID, row.Model, row.Provider, row.Route)
	}
	path = row.Route
	if strings.Contains(path, "{endpoint}") || path == "" { // logged after rendering: a chat request
		path = "/v1/chat/completions"
	}
	if model == "" {
		model = row.Provider + ":" + row.Model
	}
	raw, _ := json.Marshal(model)
	out, err = jsonsniff.Set(body, "model", raw)
	if err == nil {
		out, err = jsonsniff.Set(out, "stream", []byte("false"))
	}
	if err != nil {
		return "", nil, fmt.Errorf("the logged body is not a JSON request: %w", err)
	}
	return path, out, nil
}
