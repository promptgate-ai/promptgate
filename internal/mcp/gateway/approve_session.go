// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// askSession asks the agent's user in a legacy session: an
// elicitation/create request on the call's SSE stream, answered by the
// client's POST of the response in the same session. nil lets the call
// through; anything else is the answer to send instead.
func (g *Gateway) askSession(ctx context.Context, rq *req, c *call, name string, class config.AccessClass, args jsontext.Value) *mcp.Message {
	id := "promptgate-approval-" + rand.Text()
	idJSON, _ := json.Marshal(id)
	key, _ := mcp.IDKey(idJSON)
	answer := rq.sess.await(key)
	defer rq.sess.forget(key)
	params := map[string]any{"message": approvalMessage(name, class, rq.key.Name, args),
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{}}}
	if rq.sess.version != mcp.Version20250618 {
		params["mode"] = "form" // 2025-11-25 names the mode
	}
	m, _ := mcp.NewRequest(idJSON, "elicitation/create", params)
	if !rq.stream(m) {
		return cantAsk(rq, c, name, class)
	}
	action := "no answer"
	timer := time.NewTimer(approvalTTL)
	defer timer.Stop()
	select {
	case resp := <-answer:
		var r struct {
			Action string `json:"action"`
		}
		switch {
		case resp.Error != nil:
			action = "error"
		case json.Unmarshal(resp.Result, &r) == nil && r.Action != "":
			action = r.Action
		}
	case <-ctx.Done():
		action = "cancel"
	case <-timer.C:
	}
	g.auditAnswer(ctx, rq, name, class, action)
	if action == "accept" {
		return nil
	}
	c.status, c.guard = 403, "approval: blocked "+string(class)
	return result(map[string]any{"isError": true, "content": []map[string]string{{"type": "text",
		"text": "The user did not approve " + name + " (" + action + "); it was not called."}}})
}
