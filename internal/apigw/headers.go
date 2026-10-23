// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"net/http"
	"net/textproto"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// hopByHop are connection-level headers (RFC 9110 §7.6.1) a proxy never
// passes on, in either direction.
var hopByHop = []string{"Connection", "Keep-Alive", "Proxy-Connection", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade"}

// bodyHeaders describe the body that is forwarded; they pass even when
// headers.forward doesn't list them.
var bodyHeaders = []string{"Content-Type", "Content-Encoding"}

// responseDropped would take effect on PromptGate's own origin or
// confuse the caller about its PromptGate key.
var responseDropped = []string{"Set-Cookie", "Set-Cookie2", "Strict-Transport-Security", "Public-Key-Pins",
	"Public-Key-Pins-Report-Only", "Alt-Svc", "Www-Authenticate"}

// outHeaders builds the upstream request's headers from the caller's.
func (c *call) outHeaders(r *http.Request) http.Header {
	in, h := r.Header, http.Header{}
	conn := connectionTokens(in)
	allow := c.api.Headers.Forward
	userHeader := c.snap.Users.Header()
	for name, vals := range in {
		lower := strings.ToLower(name)
		switch {
		case slices.Contains(hopByHop, name) || conn[lower] || config.APINeverForwarded(lower) ||
			name == "Expect" || name == "Forwarded" || name == "X-Real-Ip" || name == userHeader ||
			strings.HasPrefix(name, "X-Forwarded-") || strings.HasPrefix(name, "X-Promptgate-"):
			continue
		case containsFold(c.api.Headers.Block, name):
			continue
		case len(allow) > 0 && !containsFold(allow, name) && !slices.Contains(bodyHeaders, name):
			continue
		}
		h[name] = vals
	}
	for name, v := range c.api.Headers.Set {
		h.Set(name, config.APIHeaderValue(v, c.vars))
	}
	if c.api.Forwarded {
		if ip := c.clientIP(r); ip != "" {
			h.Set("X-Forwarded-For", ip)
		}
		proto := "http"
		if r.TLS != nil {
			proto = "https"
		}
		h.Set("X-Forwarded-Proto", proto)
	}
	if _, ok := h["User-Agent"]; !ok {
		h["User-Agent"] = []string{""} // not Go's default
	}
	return h
}

// copyResponseHeaders passes the upstream's answer headers on.
func copyResponseHeaders(dst, src http.Header) {
	conn := connectionTokens(src)
	for name, vals := range src {
		if slices.Contains(hopByHop, name) || conn[strings.ToLower(name)] || slices.Contains(responseDropped, name) ||
			name == HeaderRequestID {
			continue
		}
		dst[name] = vals
	}
}

// connectionTokens are the headers a Connection header names as
// hop-by-hop.
func connectionTokens(h http.Header) map[string]bool {
	var out map[string]bool
	for _, v := range h.Values("Connection") {
		for _, t := range strings.Split(v, ",") {
			if t = strings.TrimSpace(t); t != "" {
				if out == nil {
					out = map[string]bool{}
				}
				out[strings.ToLower(t)] = true
			}
		}
	}
	return out
}

func containsFold(list []string, name string) bool {
	for _, s := range list {
		if strings.EqualFold(s, name) || textproto.CanonicalMIMEHeaderKey(s) == name {
			return true
		}
	}
	return false
}
