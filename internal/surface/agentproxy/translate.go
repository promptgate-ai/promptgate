// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/translate"
)

// translation encodes the request for a provider that speaks another
// format. The client's body is decoded once per request; each candidate
// gets its own copy with its alias's system prompt, and the alias's
// params are set on the encoded body in the provider's own naming.
func (x *exchange) translation(c selection) (*translate.Session, llm.Call, *rejection) {
	pair, _ := translate.Lookup(x.rt.family.format(), c.provider.Type) // checked by admit
	if x.canon == nil && x.canonErr == nil {
		x.canon, x.canonErr = pair.Client.DecodeRequest(x.body)
	}
	if x.canonErr != nil {
		return nil, llm.Call{}, reject(http.StatusBadRequest,
			"request cannot be translated for provider "+c.provider.Name+": "+x.canonErr.Error())
	}
	req := *x.canon
	if a := c.alias; a != nil && req.System == "" {
		req.System = a.System
	}
	sess := &translate.Session{Pair: pair, Req: &req, Provider: c.provider.Name, Model: c.model}
	call, err := sess.Encode()
	if err != nil {
		return nil, llm.Call{}, reject(http.StatusBadRequest, "request cannot be translated: "+err.Error())
	}
	if a := c.alias; a != nil {
		for _, p := range a.Params {
			if call.Body, _, err = jsonsniff.SetIfAbsent(call.Body, p.Key, p.Raw); err != nil {
				return nil, llm.Call{}, reject(http.StatusBadRequest, err.Error())
			}
		}
	}
	return sess, call, nil
}
