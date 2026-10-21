// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"context"
	"fmt"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/guard"
	"github.com/promptgate-ai/promptgate/internal/llm"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/proxy"
)

// guardLLM lets guardrails ask a model through a configured provider,
// with its server-side key, in whatever format it speaks.
type guardLLM struct {
	fwd       *proxy.Forwarder
	providers *catalog.Set
}

// GuardLLM gives guardrails outside the pipeline — the MCP gateway's —
// the same access to models.
func GuardLLM(fwd *proxy.Forwarder, providers *catalog.Set) guard.LLM {
	return guardLLM{fwd: fwd, providers: providers}
}

func (g guardLLM) Chat(ctx context.Context, provider, model string, req *llm.Request) (*llm.Response, error) {
	p, ok := g.providers.Get(provider)
	if !ok {
		return nil, fmt.Errorf("no provider %s", provider)
	}
	up, ok := llm.UpstreamFormat(p.Type)
	if !ok {
		return nil, fmt.Errorf("provider %s speaks no supported format", provider)
	}
	call, err := up.EncodeRequest(req, model)
	if err != nil {
		return nil, err
	}
	status, body, err := g.fwd.Call(ctx, p, call.Path, call.Query, call.Body)
	switch {
	case err != nil:
		return nil, fmt.Errorf("provider %s is unreachable", provider)
	case status != http.StatusOK:
		return nil, fmt.Errorf("provider %s answered %d: %s", provider, status, up.ErrorMessage(body))
	}
	return up.DecodeResponse(body)
}
