// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"errors"
	"net/http"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// EndpointPrefix names an AI Gateway endpoint as a model on the agent
// proxy's chat routes: "endpoint:summarize-ticket".
const EndpointPrefix = "endpoint:"

// VersionHeader carries the served endpoint's version in the response.
const VersionHeader = "X-PromptGate-Endpoint-Version"

// render turns a request for an AI Gateway endpoint into an ordinary
// chat request: the endpoint's model, parameters and prompts, filled
// with the client's variables or wrapped around its messages. Every
// stage after it treats the result like any other request, so endpoints
// get the same identity, guardrails, limits, budgets, fallback and log.
func render(_ *Engine, x *exchange) *rejection {
	slug, ok := x.endpointName()
	if !ok {
		return nil
	}
	if !x.rt.chat {
		return reject(http.StatusBadRequest, "endpoints answer chat requests only, not "+x.rt.path)
	}
	e, found := x.snap.Endpoints.Get(slug)
	if !found || e.Config.Disabled {
		return reject(http.StatusNotFound, "no endpoint named "+quote(slug))
	}
	if m := x.dec.Managed; m != nil && !m.AllowsEndpoint(slug) {
		return reject(http.StatusForbidden, "key "+m.Name+" may not use endpoint "+slug)
	}
	x.ev.Ext().Endpoint, x.ev.Ext().EndpointVersion, x.ep = e.Slug, e.Version, e
	x.w.Header().Set(VersionHeader, e.Version)
	body, vals, err := renderBody(x.body, e, x.rt.family)
	if err != nil {
		var ie *endpoint.InputError
		if errors.As(err, &ie) {
			return reject(http.StatusBadRequest, "endpoint "+slug+": "+ie.Error())
		}
		return reject(http.StatusBadRequest, "endpoint "+slug+": "+err.Error())
	}
	x.body, x.vals = body, vals
	if err := jsonsniff.FindInto(x.body, x.fields[:], sniffKeys...); err != nil {
		return reject(http.StatusBadRequest, "request body is not valid JSON")
	}
	x.ev.Model, _ = x.fields[0].String(x.body)
	x.ev.Stream = x.fields[1].Bool(x.body)
	if x.ev.Stream && !e.Stream {
		return reject(http.StatusBadRequest, "endpoint "+slug+" does not stream; send stream: false")
	}
	return nil
}

// endpointName reports the endpoint a request is for: the path of a
// gateway route, or an "endpoint:" model on the agent proxy.
func (x *exchange) endpointName() (string, bool) {
	if x.rt.gateway {
		return x.r.PathValue("endpoint"), true
	}
	return strings.CutPrefix(x.ev.Model, EndpointPrefix)
}

// endpointSlug is the endpoint the request is for, or "".
func (x *exchange) endpointSlug() string {
	if x.ep == nil {
		return ""
	}
	return x.ep.Slug
}

func quote(s string) string { return `"` + s + `"` }
