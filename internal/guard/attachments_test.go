// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

func TestParseBytes(t *testing.T) {
	for in, want := range map[any]int64{1024: 1024, "512KB": 512 << 10, " 20mb ": 20 << 20, "1GB": 1 << 30, "77": 77} {
		if got, err := parseBytes(in); err != nil || got != want {
			t.Errorf("parseBytes(%v) = %d %v", in, got, err)
		}
	}
	for _, in := range []any{0, -1, "", "MB", "1.5MB", "ten", true} {
		if _, err := parseBytes(in); err == nil {
			t.Errorf("parseBytes(%v): want error", in)
		}
	}
}

func TestAttachmentSettings(t *testing.T) {
	for want, rule := range map[string]config.GuardRule{
		"unreadable \"maybe\"": {"unreadable": "maybe"},
		"max_bytes":            {"max_bytes": "lots"},
		"not one of log":       {"action": "mask"},
		"field nope not found": {"nope": 1},
	} {
		if _, err := Build(config.GuardRules{AttachmentsGuard: rule}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", rule, err)
		}
	}
	// The policy alone is enough to walk requests.
	s, err := Build(config.GuardRules{AttachmentsGuard: {"action": "block"}})
	if err != nil || s == nil || !s.attach.block {
		t.Fatalf("block-only set: %+v %v", s, err)
	}
	// enabled: false switches attachment reading off, guards stay.
	s, _ = Build(config.GuardRules{AttachmentsGuard: {"enabled": false}, "t_email": {}})
	if s == nil || s.attach != nil {
		t.Errorf("disabled attachments: %+v", s)
	}
}

func inspectDoc(t *testing.T, rules config.GuardRules, source string) Result {
	t.Helper()
	s, err := Build(rules)
	if err != nil {
		t.Fatal(err)
	}
	doc := `{"messages":[{"role":"user","content":[{"type":"document","source":` + source + `}]}]}`
	res, err := s.Inspect([]byte(doc), &Request{})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestAttachmentEdgeCases(t *testing.T) {
	strict := config.GuardRules{AttachmentsGuard: {"unreadable": "block", "max_bytes": "1KB"}}
	for kind, src := range map[string]string{
		"undecodable": `{"type":"base64","data":"%%%not base64"}`,
		"too_large":   `{"type":"base64","data":"` + base64.StdEncoding.EncodeToString(make([]byte, 2048)) + `"}`,
		"file_id":     `{"type":"file","file_id":"file_123"}`,
		"remote_url":  `{"type":"url","url":"https://x.test/doc.pdf"}`,
	} {
		if res := inspectDoc(t, strict, src); res.Blocked == nil || res.Blocked.Kind != "unreadable_"+kind {
			t.Errorf("%s: %+v", kind, res.Findings)
		}
	}
	// Attachments of roles the rule doesn't cover are not read.
	toolOnly := config.GuardRules{AttachmentsGuard: {"action": "block", "roles": []any{"tool"}}}
	if res := inspectDoc(t, toolOnly, `{"type":"text","data":"hello"}`); res.Blocked != nil {
		t.Errorf("user attachment blocked by tool-only rule: %+v", res.Findings)
	}
}

func TestAttachmentScanning(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString
	pdf := `{"type":"base64","data":"` + enc(extracttest.MakePDF("write to a@b.c")) + `"}`
	if res := inspectDoc(t, config.GuardRules{"t_email": {"action": "block"}}, pdf); res.Blocked == nil ||
		res.Blocked.Where != "pdf" || !strings.Contains(res.Message, "in a pdf attachment") || res.Summary() != "t_email: blocked email [pdf]" {
		t.Errorf("pdf block: %+v %q", res.Findings, res.Message)
	}
	if res := inspectDoc(t, config.GuardRules{"t_email": {}}, pdf); res.Blocked != nil || !strings.Contains(string(res.Body), "write to [EMAIL]") {
		t.Errorf("pdf mask: %+v", res.Findings)
	}
	// Text files are masked and re-encoded, data: URL prefix kept.
	s, _ := Build(config.GuardRules{"t_email": {}, "t_size": {}})
	doc := `{"input":[{"role":"user","content":[{"type":"input_file","file_data":"data:text/csv;base64,` + enc([]byte("id,a@b.c")) + `"}]}]}`
	r := &Request{}
	res, err := s.Inspect([]byte(doc), r)
	if err != nil || !res.Rewritten || !strings.Contains(string(res.Body), `"data:text/csv;base64,`+enc([]byte("id,[EMAIL]"))+`"`) {
		t.Errorf("csv mask: %s %v", res.Body, err)
	}
	if r.Chars != len("id,a@b.c") {
		t.Errorf("attachment text counts towards size: %d", r.Chars)
	}
	// Sorted keys ("data" before "type", as Go and some SDKs write
	// them) are read too.
	sorted := `{"data":"` + enc(extracttest.MakePDF("write to a@b.c")) + `","media_type":"application/pdf","type":"base64"}`
	if res := inspectDoc(t, config.GuardRules{"t_email": {"action": "block"}}, sorted); res.Blocked == nil || res.Blocked.Where != "pdf" {
		t.Errorf("sorted pdf: %+v", res.Findings)
	}
	if res := inspectDoc(t, config.GuardRules{"t_email": {"action": "block"}}, `{"data":"write to a@b.c","type":"text"}`); res.Blocked == nil {
		t.Errorf("sorted text: %+v", res.Findings)
	}
	// Unreadable files are logged by default.
	png := `{"type":"base64","data":"` + enc([]byte("\x89PNG\r\n\x1a\n")) + `"}`
	if res := inspectDoc(t, config.GuardRules{"t_email": {}}, png); res.Blocked != nil || res.Summary() != "attachments: logged unreadable_image" {
		t.Errorf("png: %q", res.Summary())
	}
}
