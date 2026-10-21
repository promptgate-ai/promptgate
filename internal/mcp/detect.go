// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import "encoding/json/v2"

// Probe is what PromptGate learned about an upstream server from its
// server/discover probe, sent before anything else on either transport.
type Probe struct {
	Era Era
	// Version is the modern version to use; empty for legacy servers or
	// when the server speaks no modern version PromptGate knows.
	Version string
	// Supported is what the server advertised, if anything.
	Supported []string
}

// ProbeResult classifies the answer to a modern probe, following the
// spec's detection rules: a result or a recognized modern error means a
// modern server; any other error, a missing answer (nil) or a timeout
// means a legacy one. The fallback is never keyed to one error code.
func ProbeResult(resp *Message) Probe {
	switch {
	case resp == nil:
		return Probe{Era: EraLegacy}
	case resp.Kind() == KindResult:
		var d DiscoverResult
		if json.Unmarshal(resp.Result, &d) != nil {
			// A result to a request it understood: modern, version unknown.
			return Probe{Era: EraModern, Version: LatestModern}
		}
		return modern(d.SupportedVersions)
	case resp.Kind() == KindError && IsModernError(resp.Error.Code):
		return modern(SupportedVersions(resp.Error))
	}
	return Probe{Era: EraLegacy}
}

func modern(supported []string) Probe {
	p := Probe{Era: EraModern, Supported: supported}
	if len(supported) == 0 {
		p.Version = LatestModern
		return p
	}
	p.Version, _ = PickModern(supported)
	return p
}

// ProbeHTTP classifies the HTTP answer to a server/discover probe; resp
// is the JSON-RPC message from its body (nil when there was none or it
// wasn't one). The status alone decides nothing: stateless legacy
// servers answer an unknown method with 200 and an error, modern ones
// reject a version with 400 and a modern error. Only 5xx — a server
// that is down, not old — leaves the era unknown.
func ProbeHTTP(status int, resp *Message) Probe {
	if status >= 500 || status < 200 {
		return Probe{Era: EraUnknown}
	}
	return ProbeResult(resp)
}
