// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import (
	"net/http"
	"testing"
)

func TestVersions(t *testing.T) {
	for v, era := range map[string]Era{
		"2026-07-28": EraModern, "2027-03-01": EraModern,
		"2025-11-25": EraLegacy, "2025-03-26": EraLegacy, "2024-11-05": EraLegacy,
	} {
		if EraOf(v) != era {
			t.Errorf("%s: era %v, want %v", v, EraOf(v), era)
		}
	}
	if !Supported("2025-06-18") || Supported("2024-11-05") || Supported("2027-03-01") {
		t.Error("supported versions wrong")
	}
	if NegotiateLegacy("2025-06-18") != "2025-06-18" || NegotiateLegacy("2024-11-05") != LatestLegacy ||
		NegotiateLegacy("2026-07-28") != LatestLegacy {
		t.Error("legacy negotiation must answer the requested version or the latest legacy one")
	}
	if v, ok := PickModern([]string{"2027-03-01", "2026-07-28"}); !ok || v != "2026-07-28" {
		t.Errorf("pick = %q %v", v, ok)
	}
	if _, ok := PickModern([]string{"2027-03-01"}); ok {
		t.Error("no common version must fail")
	}
	if !AllowsBatch("2025-03-26") || AllowsBatch("2025-06-18") {
		t.Error("only 2025-03-26 allowed batches")
	}
	if EraModern.String() != "modern" || EraLegacy.String() != "legacy" || EraUnknown.String() != "unknown" {
		t.Error("era names")
	}
	ModernVersions()[0] = "x"
	if ModernVersions()[0] == "x" || LegacyVersions()[0] != LatestLegacy {
		t.Error("version lists must be copies")
	}
}

func TestErrors(t *testing.T) {
	for code, status := range map[int64]int{
		CodeParseError: 400, CodeHeaderMismatch: 400, CodeUnsupportedProtocolVersion: 400,
		CodeMethodNotFound: 404, CodeInternalError: 200, -1: 200,
	} {
		if HTTPStatus(code) != status {
			t.Errorf("%d: status %d, want %d", code, HTTPStatus(code), status)
		}
	}
	if !IsModernError(-32020) || !IsModernError(-32022) || IsModernError(-32023) || IsModernError(-32019) || IsModernError(CodeMethodNotFound) {
		t.Error("modern error range")
	}
	if SupportedVersions(Errorf(CodeInternalError, "x")) != nil || SupportedVersions(nil) != nil {
		t.Error("only an unsupported-version error lists versions")
	}
	if e := Errorf(CodeInvalidParams, "bad %s", "x"); e.Error() != "mcp error -32602: bad x" {
		t.Errorf("message = %s", e)
	}
}

func TestProbe(t *testing.T) {
	msg := func(s string) *Message { return decoded(t, s) }
	discover := msg(`{"jsonrpc":"2.0","id":1,"result":{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{}}}`)
	future := msg(`{"jsonrpc":"2.0","id":1,"result":{"supportedVersions":["2027-03-01"],"capabilities":{}}}`)
	unsupported := msg(`{"jsonrpc":"2.0","id":1,"error":{"code":-32022,"message":"m","data":{"supported":["2026-07-28","2025-11-25"],"requested":"x"}}}`)
	notFound := msg(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"Method not found"}}`)
	noSession := msg(`{"jsonrpc":"2.0","error":{"code":-32000,"message":"Bad Request: Server not initialized"}}`)

	for name, c := range map[string]struct {
		got Probe
		era Era
		ver string
	}{
		"discover":            {ProbeResult(discover), EraModern, "2026-07-28"},
		"only newer versions": {ProbeResult(future), EraModern, ""},
		"unsupported version": {ProbeResult(unsupported), EraModern, "2026-07-28"},
		"silent (timeout)":    {ProbeResult(nil), EraLegacy, ""},
		"unknown method":      {ProbeResult(notFound), EraLegacy, ""},
		"http 200 + error":    {ProbeHTTP(200, notFound), EraLegacy, ""},
		"http 400 modern":     {ProbeHTTP(400, unsupported), EraModern, "2026-07-28"},
		"http 400 legacy":     {ProbeHTTP(400, noSession), EraLegacy, ""},
		"http 400 empty":      {ProbeHTTP(http.StatusBadRequest, nil), EraLegacy, ""},
		"http 405":            {ProbeHTTP(405, nil), EraLegacy, ""},
		"http 503":            {ProbeHTTP(503, nil), EraUnknown, ""},
		"http 200 discover":   {ProbeHTTP(200, discover), EraModern, "2026-07-28"},
	} {
		if c.got.Era != c.era || c.got.Version != c.ver {
			t.Errorf("%s: %+v, want %v %q", name, c.got, c.era, c.ver)
		}
	}
}
