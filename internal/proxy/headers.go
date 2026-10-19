// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"net/http"
	"strings"
)

// hopHeaders are connection-scoped (RFC 9110 §7.6.1) and never forwarded.
var hopHeaders = []string{
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// requestDrop lists inbound headers replaced or withheld by the proxy:
// credentials (re-issued per provider), framing, compression (the proxy
// requests identity encoding so it can read usage from responses), and
// browser cookies, which providers never need.
var requestDrop = map[string]bool{
	"Host": true, "Content-Length": true, "Accept-Encoding": true, "Cookie": true,
	"Authorization": true, "X-Api-Key": true, "Api-Key": true, "X-Goog-Api-Key": true,
}

// vendorPrefixes mark headers of one provider's SDK (anthropic-version,
// openai-beta, …); they are dropped when a request is translated.
var vendorPrefixes = []string{"Anthropic-", "Openai-", "X-Stainless-"}

// copyRequestHeaders copies client headers that are safe to forward;
// translated requests also lose the client SDK's vendor headers, and
// withhold (canonical, may be empty) is never forwarded.
func copyRequestHeaders(dst, src http.Header, translated bool, withhold string) {
	for k, vv := range src {
		if requestDrop[k] || isHop(k) || strings.HasPrefix(k, "X-Promptgate-") || k == withhold || translated && isVendor(k) {
			continue
		}
		dst[k] = append([]string(nil), vv...)
	}
	removeConnectionTokens(dst, src)
}

// copyResponseHeaders copies upstream headers to the client.
func copyResponseHeaders(dst, src http.Header) {
	for k, vv := range src {
		if isHop(k) {
			continue
		}
		dst[k] = append(dst[k][:0], vv...)
	}
	removeConnectionTokens(dst, src)
}

func isVendor(k string) bool {
	for _, p := range vendorPrefixes {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

func isHop(k string) bool {
	for _, h := range hopHeaders {
		if k == h {
			return true
		}
	}
	return false
}

// removeConnectionTokens drops headers named in the Connection header.
func removeConnectionTokens(dst, src http.Header) {
	for _, v := range src.Values("Connection") {
		for _, name := range strings.Split(v, ",") {
			if name = strings.TrimSpace(name); name != "" {
				dst.Del(name)
			}
		}
	}
}
