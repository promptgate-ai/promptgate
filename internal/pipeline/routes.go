// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package pipeline carries every LLM request through the same stages —
// authentication, identity, routing, guardrails, budgets, limits,
// fallback, forwarding and logging — whichever surface received it.
// Surfaces differ only in the routes they mount.
package pipeline

import (
	"errors"
	"fmt"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/translate"
)

// Family is the wire format a route speaks.
type Family int

// Wire formats.
const (
	FamilyOpenAI Family = iota
	FamilyAnthropic
)

// format names the family's wire format in the llm registry.
func (f Family) format() string {
	if f == FamilyAnthropic {
		return "anthropic"
	}
	return "openai"
}

// ProviderHeader lets a client pick the provider explicitly.
const ProviderHeader = "X-Promptgate-Provider"

type route struct {
	method   string
	path     string // inbound path below the mount point
	upstream string // appended to the provider base URL
	family   Family
	system   systemSlot // where an alias system prompt goes
	chat     bool       // a chat route: translatable to other formats
	gateway  bool       // the path names an AI Gateway endpoint
	logPath  string     // mount prefix + path, set by Register
}

// Routes is a group of routes one surface mounts.
type Routes []route

// AgentProxyRoutes are the OpenAI and Anthropic API paths: pointing
// OPENAI_BASE_URL or ANTHROPIC_BASE_URL at PromptGate is the whole
// integration for SDKs and coding agents.
var AgentProxyRoutes = Routes{
	{"POST", "/v1/chat/completions", "/chat/completions", FamilyOpenAI, systemMessages, true, false, ""},
	{"POST", "/v1/completions", "/completions", FamilyOpenAI, systemNone, false, false, ""},
	{"POST", "/v1/embeddings", "/embeddings", FamilyOpenAI, systemNone, false, false, ""},
	{"POST", "/v1/responses", "/responses", FamilyOpenAI, systemInstructions, false, false, ""},
	{"GET", "/v1/models", "/models", FamilyOpenAI, systemNone, false, false, ""},
	{"POST", "/v1/messages", "/messages", FamilyAnthropic, systemTopLevel, true, false, ""},
	{"POST", "/v1/messages/count_tokens", "/messages/count_tokens", FamilyAnthropic, systemTopLevel, false, false, ""},
}

// GatewayRoutes serve AI Gateway endpoints: POST {mount}/{endpoint}
// with {"variables": …} or {"messages": …}, answered like OpenAI Chat
// Completions.
var GatewayRoutes = Routes{
	{method: "POST", path: "/{endpoint}", upstream: "/chat/completions", family: FamilyOpenAI,
		system: systemMessages, chat: true, gateway: true},
}

// selection is the routing outcome for one request.
type selection struct {
	provider *catalog.Provider
	model    string          // model to send upstream (prefix stripped)
	rewrite  bool            // body must be rewritten (model, alias params)
	alias    *snapshot.Alias // set when the model named an alias
	apiKey   string          // credential sent upstream, set by admit
	// translate is set by admit when the provider speaks another format.
	translate bool
}

var (
	errUnknownProvider = errors.New("unknown provider")
	errUnknownAlias    = errors.New("unknown model alias")
)

// selectProvider picks the upstream in this order:
//  1. a model alias ("fast" or "promptgate:fast") — operator config wins
//  2. X-Promptgate-Provider header
//  3. "provider:model" prefix in the model name
//  4. the distinctive prefix of a passthrough key (gsk_ → groq)
//  5. the default provider (Anthropic routes fall back to `anthropic`)
func selectProvider(s *snapshot.Snapshot, fam Family, header, model, passKey string) (selection, error) {
	if a, explicit := s.Alias(model); a != nil {
		return selection{provider: a.Provider, model: a.Model, rewrite: true, alias: a}, nil
	} else if explicit {
		return selection{}, fmt.Errorf("%w %q", errUnknownAlias, model)
	}
	set := s.Providers
	if header != "" {
		p, ok := set.Get(header)
		if !ok {
			return selection{}, fmt.Errorf("%w %q", errUnknownProvider, header)
		}
		return withPrefix(selection{provider: p, model: model}, set), nil
	}
	if sel := withPrefix(selection{model: model}, set); sel.provider != nil {
		return sel, nil
	}
	if passKey != "" {
		if p, ok := set.MatchKey(passKey); ok {
			return selection{provider: p, model: model}, nil
		}
	}
	def := set.Default
	if fam == FamilyAnthropic && def.Type != "anthropic" {
		if a, ok := set.Get("anthropic"); ok {
			def = a
		}
	}
	return selection{provider: def, model: model}, nil
}

// withPrefix strips a "provider:" prefix naming a known provider. The
// colon form never collides with real model ids: Ollama tags such as
// "llama3:8b" don't start with a provider name, and OpenRouter ids use "/".
func withPrefix(sel selection, set *catalog.Set) selection {
	name, rest, ok := strings.Cut(sel.model, ":")
	if !ok || rest == "" {
		return sel
	}
	p, known := set.Get(name)
	if !known || (sel.provider != nil && sel.provider != p) {
		return sel
	}
	return selection{provider: p, model: rest, rewrite: true}
}

// serves reports how p can serve rt: as is (byte for byte), translated
// between formats, or not at all. OpenAI routes reach Anthropic through
// its OpenAI-compatible API; only chat routes translate.
func serves(rt route, p *catalog.Provider) (translated, ok bool) {
	switch p.Type {
	case "anthropic":
		return false, true
	case "openai", "openai-compatible":
		if rt.family == FamilyOpenAI {
			return false, true
		}
	}
	if !rt.chat {
		return false, false
	}
	_, ok = translate.Lookup(rt.family.format(), p.Type)
	return true, ok
}

// authScheme is how the key must be sent for this route and provider.
func authScheme(fam Family, p *catalog.Provider) catalog.AuthScheme {
	if p.Auth == catalog.AuthNone {
		return catalog.AuthNone
	}
	if fam == FamilyOpenAI && p.Type == "anthropic" {
		return catalog.AuthBearer // Anthropic's OpenAI-compatible endpoint
	}
	return p.Auth
}
