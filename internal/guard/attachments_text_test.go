// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

func TestMaskedFilesBecomeText(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString
	pdf := enc(extracttest.MakePDF("write to a@b.c"))
	docx := enc(extracttest.MakeDOCX("write to a@b.c"))
	note := `[PromptGate: this PDF file was replaced by its text`
	email := config.GuardRules{"t_email": {"roles": []any{"user", "tool"}}}
	for name, c := range map[string]struct {
		doc       string
		want      []string // in the body
		gone      []string // not in the body
		unchanged bool
	}{
		"anthropic": {
			doc:  `{"messages":[{"role":"user","content":[{"type":"document","title":"Q3","source":{"type":"base64","media_type":"application/pdf","data":"` + pdf + `"}}]}]}`,
			want: []string{`{"type":"document","title":"Q3","source":{"type":"text","media_type":"text/plain","data":"` + note, `write to [EMAIL]`},
		},
		"anthropic tool result": {
			doc:  `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"document","source":{"data":"` + pdf + `","media_type":"application/pdf","type":"base64"}}]}]}]}`,
			want: []string{`"content":[{"type":"document","source":{"type":"text","media_type":"text/plain","data":"` + note},
		},
		"openai chat, masked name before the file, mail after it": {
			doc:  `{"messages":[{"role":"user","content":[{"type":"text","text":"see"},{"type":"file","file":{"filename":"a@b.c.pdf","file_data":"data:application/pdf;base64,` + pdf + `"}},{"type":"text","text":"cc a@b.c"}]}]}`,
			want: []string{`[{"type":"text","text":"see"},{"type":"text","text":"` + note, `write to [EMAIL]"},{"type":"text","text":"cc [EMAIL]"}]`},
			gone: []string{"filename", "file_data"},
		},
		"responses": {
			doc:  `{"input":[{"role":"user","content":[{"type":"input_file","filename":"d.docx","file_data":"data:application/vnd.openxmlformats-officedocument.wordprocessingml.document;base64,` + docx + `"}]}]}`,
			want: []string{`"content":[{"type":"input_text","text":"[PromptGate: this DOCX file was replaced by its text`, `write to [EMAIL]`},
		},
		"nowhere to put text": {
			doc:       `{"messages":[{"role":"user","content":[{"type":"other","file_data":"data:application/pdf;base64,` + pdf + `"}]}]}`,
			unchanged: true,
		},
	} {
		s, err := Build(email)
		if err != nil {
			t.Fatal(err)
		}
		res, err := s.Inspect([]byte(c.doc), &Request{})
		if err != nil {
			t.Fatal(err)
		}
		body := string(res.Body)
		if c.unchanged {
			if res.Blocked == nil || res.Blocked.Kind != "unmaskable_pdf" {
				t.Errorf("%s: %+v", name, res.Findings)
			}
			continue
		}
		if res.Blocked != nil || !res.Rewritten || !json.Valid(res.Body) || !strings.Contains(res.Summary(), "attachments: logged rewritten_") {
			t.Errorf("%s: %s %q", name, body, res.Summary())
		}
		for _, w := range c.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: no %s in\n%s", name, w, body)
			}
		}
		for _, g := range append(c.gone, "a@b.c", "base64,") {
			if strings.Contains(body, g) {
				t.Errorf("%s: %s left in\n%s", name, g, body)
			}
		}
	}
	// masked: block keeps the old refusal.
	keep := config.GuardRules{"t_email": {}, AttachmentsGuard: {"masked": "block"}}
	src := `{"type":"base64","data":"` + pdf + `"}`
	if res := inspectDoc(t, keep, src); res.Blocked == nil || res.Blocked.Kind != "unmaskable_pdf" {
		t.Errorf("masked block: %+v", res.Findings)
	}
	if _, err := Build(config.GuardRules{AttachmentsGuard: {"masked": "maybe"}}); err == nil || !strings.Contains(err.Error(), `masked "maybe"`) {
		t.Errorf("masked maybe: %v", err)
	}
}
