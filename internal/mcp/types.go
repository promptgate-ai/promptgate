// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Methods PromptGate routes or answers itself.
const (
	MethodInitialize            = "initialize"
	MethodInitialized           = "notifications/initialized"
	MethodDiscover              = "server/discover"
	MethodPing                  = "ping"
	MethodToolsList             = "tools/list"
	MethodToolsCall             = "tools/call"
	MethodPromptsList           = "prompts/list"
	MethodPromptsGet            = "prompts/get"
	MethodResourcesList         = "resources/list"
	MethodResourcesRead         = "resources/read"
	MethodResourceTemplatesList = "resources/templates/list"
	MethodSubscriptionsListen   = "subscriptions/listen"
	MethodCancelled             = "notifications/cancelled"
	MethodProgress              = "notifications/progress"
)

// Result types (2026-07-28). An absent resultType means complete.
const (
	ResultComplete      = "complete"
	ResultInputRequired = "input_required"
)

// Implementation names a client or server.
type Implementation struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitzero"`
	Version string `json:"version"`
}

// InitializeParams opens a legacy session.
type InitializeParams struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    jsontext.Value `json:"capabilities,omitzero"`
	ClientInfo      Implementation `json:"clientInfo"`
}

// InitializeResult answers it.
type InitializeResult struct {
	ProtocolVersion string         `json:"protocolVersion"`
	Capabilities    jsontext.Value `json:"capabilities"`
	ServerInfo      Implementation `json:"serverInfo"`
	Instructions    string         `json:"instructions,omitzero"`
}

// DiscoverResult answers server/discover.
type DiscoverResult struct {
	ResultType        string         `json:"resultType"`
	SupportedVersions []string       `json:"supportedVersions"`
	Capabilities      jsontext.Value `json:"capabilities"`
	Instructions      string         `json:"instructions,omitzero"`
	TTLMs             *int64         `json:"ttlMs,omitzero"`
	CacheScope        string         `json:"cacheScope,omitzero"`
	Meta              jsontext.Value `json:"_meta,omitzero"`
}

// ListParams are the paging parameters of every */list request.
type ListParams struct {
	Cursor string `json:"cursor,omitzero"`
}

// ListInfo is what every */list result carries besides its items:
// the next page and, from 2026-07-28, how long it may be cached.
type ListInfo struct {
	NextCursor string `json:"nextCursor,omitzero"`
	TTLMs      *int64 `json:"ttlMs,omitzero"`
	CacheScope string `json:"cacheScope,omitzero"`
}

// CallParams are a tools/call's (and prompts/get's) parameters.
type CallParams struct {
	Name      string         `json:"name"`
	Arguments jsontext.Value `json:"arguments,omitzero"`
}

// ResultType reads a result's resultType; absent means complete, as
// legacy servers never send one.
func ResultType(result jsontext.Value) string {
	var f [1]jsonsniff.Field
	if jsonsniff.FindInto(result, f[:], "resultType") != nil || !f[0].Found {
		return ResultComplete
	}
	if s, ok := f[0].String(result); ok {
		return s
	}
	return ""
}

// WithResultType gives a result the resultType modern clients require,
// keeping one that is already there.
func WithResultType(result jsontext.Value) jsontext.Value {
	if result == nil {
		result = jsontext.Value(`{}`)
	}
	out, _, err := jsonsniff.SetIfAbsent(result, "resultType", []byte(`"complete"`))
	if err != nil {
		return result
	}
	return out
}

// decodeParams decodes params (nil = empty object) into v.
func decodeParams(params jsontext.Value, v any) *Error {
	if params == nil {
		params = jsontext.Value(`{}`)
	}
	if err := json.Unmarshal(params, v); err != nil {
		return Errorf(CodeInvalidParams, "invalid params: %v", err)
	}
	return nil
}

// Call decodes a tools/call or prompts/get request's parameters.
func Call(m *Message) (CallParams, *Error) {
	var p CallParams
	if e := decodeParams(m.Params, &p); e != nil {
		return p, e
	}
	if p.Name == "" {
		return p, Errorf(CodeInvalidParams, "invalid params: name is required")
	}
	if p.Arguments != nil && p.Arguments.Kind() != '{' {
		return p, Errorf(CodeInvalidParams, "invalid params: arguments must be an object")
	}
	return p, nil
}

// Initialize decodes an initialize request's parameters.
func Initialize(m *Message) (InitializeParams, *Error) {
	var p InitializeParams
	if e := decodeParams(m.Params, &p); e != nil {
		return p, e
	}
	if p.ProtocolVersion == "" {
		return p, Errorf(CodeInvalidParams, "invalid params: protocolVersion is required")
	}
	return p, nil
}
