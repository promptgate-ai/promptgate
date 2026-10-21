// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// Reserved _meta keys.
const (
	MetaProtocolVersion    = "io.modelcontextprotocol/protocolVersion"
	MetaClientInfo         = "io.modelcontextprotocol/clientInfo"
	MetaClientCapabilities = "io.modelcontextprotocol/clientCapabilities"
	MetaLogLevel           = "io.modelcontextprotocol/logLevel"
	MetaServerInfo         = "io.modelcontextprotocol/serverInfo"
	MetaSubscriptionID     = "io.modelcontextprotocol/subscriptionId"
	MetaProgressToken      = "progressToken"
)

// RequestMeta is the protocol metadata a request carries in
// params._meta. Legacy requests carry none of it but the progress token.
type RequestMeta struct {
	ProtocolVersion    string
	ClientInfo         *Implementation
	ClientCapabilities jsontext.Value
	LogLevel           string
	ProgressToken      jsontext.Value
}

// ReadMeta reads params._meta. Absent params or _meta give a zero
// RequestMeta; a _meta that isn't an object, or reserved keys of the
// wrong type, are InvalidParams.
func ReadMeta(params jsontext.Value) (RequestMeta, *Error) {
	var rm RequestMeta
	raw, e := metaOf(params)
	if e != nil || raw == nil {
		return rm, e
	}
	var m map[string]jsontext.Value
	if err := json.Unmarshal(raw, &m); err != nil {
		return rm, Errorf(CodeInvalidParams, "invalid params: _meta: %v", err)
	}
	for key, dst := range map[string]any{
		MetaProtocolVersion: &rm.ProtocolVersion,
		MetaClientInfo:      &rm.ClientInfo,
		MetaLogLevel:        &rm.LogLevel,
	} {
		if v, ok := m[key]; ok {
			if err := json.Unmarshal(v, dst); err != nil {
				return RequestMeta{}, Errorf(CodeInvalidParams, "invalid params: _meta %s: %v", key, err)
			}
		}
	}
	rm.ClientCapabilities = m[MetaClientCapabilities]
	rm.ProgressToken = m[MetaProgressToken]
	return rm, nil
}

// Era is the era a request was sent in: modern when it names its
// protocol version in _meta.
func (rm RequestMeta) Era() Era {
	if rm.ProtocolVersion != "" {
		return EraModern
	}
	return EraLegacy
}

// CheckModern applies the 2026-07-28 rules to a per-request call: the
// version and the capabilities are required, and the version must be a
// modern one PromptGate speaks.
func (rm RequestMeta) CheckModern() *Error {
	if rm.ProtocolVersion == "" || rm.ClientCapabilities == nil {
		return Errorf(CodeInvalidParams, "invalid params: _meta must carry %s and %s",
			MetaProtocolVersion, MetaClientCapabilities)
	}
	if rm.ClientCapabilities.Kind() != '{' {
		return Errorf(CodeInvalidParams, "invalid params: %s must be an object", MetaClientCapabilities)
	}
	if !IsModern(rm.ProtocolVersion) || !Supported(rm.ProtocolVersion) {
		return UnsupportedVersion(rm.ProtocolVersion, ModernVersions())
	}
	return nil
}

// metaOf returns the raw params._meta object, nil when absent.
func metaOf(params jsontext.Value) (jsontext.Value, *Error) {
	if len(params) == 0 {
		return nil, nil
	}
	var f [1]jsonsniff.Field
	if err := jsonsniff.FindInto(params, f[:], "_meta"); err != nil {
		return nil, Errorf(CodeInvalidParams, "invalid params: %v", err)
	}
	if !f[0].Found {
		return nil, nil
	}
	raw := jsontext.Value(f[0].Raw(params))
	if raw.Kind() != '{' {
		return nil, Errorf(CodeInvalidParams, "invalid params: _meta must be an object")
	}
	return raw, nil
}

// EditMeta returns params with _meta members set (raw JSON values) and
// removed; other members and the rest of params are kept byte for byte.
// The gateway uses it to translate between eras: it adds the modern
// fields when calling a modern server for a legacy client and strips
// them the other way round. params may be nil.
func EditMeta(params jsontext.Value, set map[string]jsontext.Value, remove ...string) (jsontext.Value, *Error) {
	meta, e := metaOf(params)
	if e != nil {
		return nil, e
	}
	if meta == nil {
		if len(set) == 0 {
			return params, nil
		}
		meta = jsontext.Value(`{}`)
	}
	out := []byte(meta)
	var err error
	for _, k := range remove {
		if out, err = jsonsniff.Remove(out, k); err != nil {
			return nil, Errorf(CodeInvalidParams, "invalid params: %v", err)
		}
	}
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	slices.Sort(keys) // deterministic output
	for _, k := range keys {
		if out, err = jsonsniff.Set(out, k, set[k]); err != nil {
			return nil, Errorf(CodeInvalidParams, "invalid params: %v", err)
		}
	}
	if params == nil {
		params = jsontext.Value(`{}`)
	}
	res, err := jsonsniff.Set(params, "_meta", out)
	if err != nil {
		return nil, Errorf(CodeInvalidParams, "invalid params: %v", err)
	}
	return res, nil
}

// ModernMeta is the _meta a request to a modern server needs.
func ModernMeta(version string, client Implementation, caps jsontext.Value) map[string]jsontext.Value {
	info, _ := json.Marshal(client)
	if caps == nil {
		caps = jsontext.Value(`{}`)
	}
	v, _ := json.Marshal(version)
	return map[string]jsontext.Value{
		MetaProtocolVersion:    v,
		MetaClientInfo:         info,
		MetaClientCapabilities: caps,
	}
}

// modernKeys are the per-request fields a legacy server must not see.
var modernKeys = []string{MetaProtocolVersion, MetaClientInfo, MetaClientCapabilities, MetaLogLevel}

// StripModernMeta removes the per-request protocol fields from params,
// for forwarding a modern client's request to a legacy server.
func StripModernMeta(params jsontext.Value) (jsontext.Value, *Error) {
	return EditMeta(params, nil, modernKeys...)
}
