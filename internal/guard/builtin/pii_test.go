// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard"
)

func detectPII(t *testing.T, settings map[string]any, text string) []string {
	t.Helper()
	impl, err := newPII(settings)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	impl.(*pii).Detect(text, func(m guard.Match) { got = append(got, m.Kind+"="+text[m.Start:m.End]) })
	return got
}

func TestPIIFinds(t *testing.T) {
	for text, want := range map[string]string{
		"Mail john.doe+tag@mail.example.co.uk, thanks": "email=john.doe+tag@mail.example.co.uk",
		"<a href=\"mailto:Ana_B@firma.de\">":           "email=Ana_B@firma.de",
		"(x@y.io)":                                     "email=x@y.io",
		"Wire to DE89 3704 0044 0532 0130 00 today":    "iban=DE89 3704 0044 0532 0130 00",
		"IBAN: DE89370400440532013000.":                "iban=DE89370400440532013000",
		"gb29 nwbk 6016 1331 9268 19":                  "iban=gb29 nwbk 6016 1331 9268 19",
		"Card 4111 1111 1111 1111 please":              "credit_card=4111 1111 1111 1111",
		"card: 5500-0000-0000-0004.":                   "credit_card=5500-0000-0000-0004",
		"amex 378282246310005":                         "credit_card=378282246310005",
		"€4111111111111111":                            "credit_card=4111111111111111",
		"maestro 501800000009":                         "credit_card=501800000009",
		"uatp 135410014004955":                         "credit_card=135410014004955",
		"unionpay 8171999927660000":                    "credit_card=8171999927660000",
		"jcb 180000000000002":                          "credit_card=180000000000002",
		"My SSN is 123-45-6789.":                       "ssn=123-45-6789",
		"ssn 123 45 6789":                              "ssn=123 45 6789",
		"SSN: 123456789":                               "ssn=123456789",
		"123456789 is the social on file":              "ssn=123456789",
		"server 10.0.0.1 is down":                      "ip_address=10.0.0.1",
		"net 192.168.1.0/24":                           "ip_address=192.168.1.0",
		"http://10.1.2.3:8080/x":                       "ip_address=10.1.2.3",
		"v6 2001:db8::8a2e:370:7334.":                  "ip_address=2001:db8::8a2e:370:7334",
		"[fe80::1]:443":                                "ip_address=fe80::1",
		"::ffff:10.1.2.3":                              "ip_address=::ffff:10.1.2.3",
		"Call +49 30 12345678.":                        "phone=+49 30 12345678",
		"Tel.:+1 (555) 123-4567":                       "phone=+1 (555) 123-4567",
		"+491711234567":                                "phone=+491711234567",
		"0049 30 1234567":                              "phone=0049 30 1234567",
		"(555)123-4567":                                "phone=(555)123-4567",
		"(030) 1234567":                                "phone=(030) 1234567",
		"555-123-4567 2 times":                         "phone=555-123-4567",
		"1-555-123-4567":                               "phone=1-555-123-4567",
		"555.123.4567":                                 "phone=555.123.4567",
		"030 12345678":                                 "phone=030 12345678",
		"0171/1234567":                                 "phone=0171/1234567",
		"089 123 45 67":                                "phone=089 123 45 67",
	} {
		if got := strings.Join(detectPII(t, nil, text), "|"); got != want {
			t.Errorf("%q: got %q, want %q", text, got, want)
		}
	}
}

func TestPIIIgnores(t *testing.T) {
	for _, text := range []string{
		"released 2026-10-19 as v1.2.3, see 01.02.2026",
		"pi is 3.14159265358979 and e is 2.718281828459045",
		"order 1234567890, invoice 42, timestamp 1760000000000",
		"at 12:30:45, MAC 00:1A:2B:3C:4D:5E, std::vector, a::b",
		"1.2.3.4.5 and 999.1.1.1 and 10.0.0",
		"listen 127.0.0.1:7878, 0.0.0.0, [::1]:80, :: and version 6.8.0.0",
		"postgres://user:pa55@db.example.com/app and git@host",
		"a@b x@y.c1 @handle foo@.com",
		"DE89 3704 0044 0532 0130 01",       // wrong check digits
		"DE8937040044053201300",             // too short
		"XX89370400440532013000",            // no such country
		"4111 1111 1111 1112",               // fails Luhn
		"1234 5678 9012 3456 7",             // starts with 1
		"at 1760000000006 ms",               // a timestamp passing Luhn
		"ref 401800000009 7000000000000009", // 12 digits only for Maestro
		"666-12-3456 000-12-3456 123-00-4567 123-45-0000 912-34-5678",
		"call 555-123-4567-8 or 5551234567 or 01711234567",
		"version 1 234 567 89",
		"ref123456789 and 123456789", // bare nine digits, no context
		"ABC-123-45-6789x",
		"(030) 123/4567 and (030)(123) 4567", // mixed separators after a parenthesis
	} {
		if got := detectPII(t, nil, text); len(got) > 0 {
			t.Errorf("%q: false positives %q", text, got)
		}
	}
}

func TestPIISettings(t *testing.T) {
	bad := map[string]map[string]any{
		`unknown pii kind "passport"`:      {"kinds": []any{"passport"}},
		"no pii kinds left to detect":      {"kinds": []any{}},
		"custom[0]: kind and pattern":      {"custom": []any{map[string]any{"kind": "x"}}},
		`custom[0]: kind "email" is built`: {"custom": []any{map[string]any{"kind": "email", "pattern": "x"}}},
		"custom[0]: error parsing regexp":  {"custom": []any{map[string]any{"kind": "x", "pattern": "("}}},
		"field kind not found":             {"kind": "email"},
	}
	for want, s := range bad {
		if _, err := newPII(s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v", want, err)
		}
	}
	// Only the chosen kinds; validation off accepts any check digits.
	text := "a@b.io 4111 1111 1111 1112 DE00370400440532013000 999-12-3456"
	if got := strings.Join(detectPII(t, map[string]any{"kinds": []any{"credit_card", "iban", "ssn"}, "validate": false}, text), "|"); got !=
		"credit_card=4111 1111 1111 1112|iban=DE00370400440532013000|ssn=999-12-3456" {
		t.Errorf("unvalidated: %s", got)
	}
	// Custom patterns only, in v1's /re/flags form too.
	got := detectPII(t, map[string]any{"kinds": []any{}, "custom": []any{
		map[string]any{"kind": "employee_id", "pattern": `/emp-\d{6}/i`},
		map[string]any{"kind": "empty", "pattern": `x*`},
	}}, "ids EMP-123456, emp-654321 and a@b.io")
	if strings.Join(got, "|") != "employee_id=EMP-123456|employee_id=emp-654321" {
		t.Errorf("custom: %q", got)
	}
}

func TestPIIAllow(t *testing.T) {
	got := detectPII(t, map[string]any{"allow": []any{"Support@Acme.com", "@example.org", "10.0.0.1"}},
		"support@acme.com, x@example.org, y@other.org, 10.0.0.1, 10.0.0.2")
	if strings.Join(got, "|") != "email=y@other.org|ip_address=10.0.0.2" {
		t.Errorf("allow: %q", got)
	}
}

func TestPIIMaskAndBlock(t *testing.T) {
	res := inspect(t, config.GuardRules{"pii": {}}, user("Mail ana@firma.de or call +49 30 12345678, IBAN DE89370400440532013000"))
	want := user("Mail [EMAIL] or call [PHONE], IBAN [IBAN]")
	if string(res.Body) != want || res.Summary() != "pii: masked email; pii: masked iban; pii: masked phone" {
		t.Errorf("mask: %s / %s", res.Body, res.Summary())
	}
	res = inspect(t, config.GuardRules{"pii": {"action": "block", "kinds": []any{"credit_card"}}}, user("card 4111111111111111"))
	if res.Blocked == nil || res.Blocked.Kind != "credit_card" {
		t.Errorf("block: %+v", res)
	}
	// Secrets run first and claim URL credentials.
	res = inspect(t, config.GuardRules{"pii": {}, "secrets": {"action": "mask"}}, user("db postgres://app:s3cr3tPassw0rd@db.example.com/x"))
	if strings.Contains(res.Summary(), "email") {
		t.Errorf("url credentials reported as email: %s", res.Summary())
	}
}

func FuzzPII(f *testing.F) {
	for _, s := range []string{"+1 (555) 123-4567", "DE89 3704", "a@b.io", "::1", "(((", "+", "1.2.3.4/", "4111 1111 1111 1111"} {
		f.Add(s)
	}
	impl, _ := newPII(nil)
	f.Fuzz(func(t *testing.T, text string) {
		impl.(*pii).Detect(text, func(m guard.Match) {
			if m.Start < 0 || m.End > len(text) || m.Start >= m.End {
				t.Fatalf("bad match %+v in %q", m, text)
			}
		})
	})
}
