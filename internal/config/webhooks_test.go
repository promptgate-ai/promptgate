// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"strings"
	"testing"
	"time"
)

func TestWebhookLoad(t *testing.T) {
	body := `webhooks:
  ops:
    url: https://hooks.example.com/promptgate
    secret: ${WEBHOOK_SECRET}
    events: [budget.*, mcp.server_down, "key.*"]
    headers: { X-Team: "${TEAM}" }
  siem:
    url: http://10.0.0.9/ingest
    secret: whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw
    events: ["*"]
    private: true
    timeout: 30s
`
	cfg, _, err := Load(Options{Path: write(t, body), Getenv: env(map[string]string{
		"WEBHOOK_SECRET": "0123456789abcdef0123456789abcdef", "TEAM": "platform"})})
	if err != nil {
		t.Fatal(err)
	}
	ops, siem := cfg.Webhooks["ops"], cfg.Webhooks["siem"]
	if ops.Timeout != DefaultWebhookTimeout || ops.Headers["X-Team"] != "platform" || siem.Timeout.Std() != 30*time.Second {
		t.Fatalf("loaded %+v %+v", ops, siem)
	}
	if !ops.Wants("budget.exceeded") || !ops.Wants("key.created") || ops.Wants("mcp.server_up") || !siem.Wants("auth.login") {
		t.Fatal("event filters")
	}
	if k, _ := siem.SigningKey(); len(k) != 24 {
		t.Fatalf("whsec_ key is %d bytes", len(k))
	}
	off := ops
	off.Disabled = true
	if off.Wants("budget.exceeded") {
		t.Fatal("a disabled webhook wants nothing")
	}
}

func TestWebhookInvalid(t *testing.T) {
	good := `url: https://h.example, secret: "0123456789abcdef0123456789abcdef", events: ["*"]`
	for fields, want := range map[string]string{
		`url: ftp://h, secret: "0123456789abcdef0123456789abcdef", events: ["*"]`:                 "absolute http(s) URL",
		`url: "https://u:p@h.example", secret: "0123456789abcdef0123456789abcdef", events: ["*"]`: "credentials in the URL",
		`url: https://h.example, secret: short, events: ["*"]`:                                    "at least 24 bytes",
		`url: https://h.example, secret: "whsec_!!", events: ["*"]`:                               "base64",
		`url: https://h.example, secret: whsec_c2hvcnQ=, events: ["*"]`:                           "decoded key is 5 bytes",
		`url: https://h.example, secret: "0123456789abcdef0123456789abcdef"`:                      "name at least one event",
		`url: https://h.example, secret: "0123456789abcdef0123456789abcdef", events: [budgets.*]`: "matches no event type",
		good + `, headers: { Webhook-Signature: x }`:                                              "set by every delivery",
		good + `, headers: { "bad header": x }`:                                                   "not a header name",
		good + `, timeout: 5m`:                                                                    "between 1s and 1m",
	} {
		_, _, err := Load(Options{Path: write(t, "webhooks:\n  x: { "+fields+" }\n")})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", fields, err, want)
		}
	}
	if _, _, err := Load(Options{Path: write(t, "webhooks:\n  Bad_Name: { "+good+" }\n")}); err == nil {
		t.Error("bad name accepted")
	}
}
