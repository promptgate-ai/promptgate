// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard/extract/extracttest"
)

var b64 = base64.StdEncoding.EncodeToString

// anthropicDoc is a Messages request with one document block.
func anthropicDoc(source string) string {
	return `{"model":"claude","max_tokens":5,"messages":[{"role":"user","content":[` +
		`{"type":"document","source":` + source + `},{"type":"text","text":"Summarise this."}]}]}`
}

func falconGuards(extra config.GuardRules, keys map[string]config.GuardRules) func(*config.Config) {
	rules := config.GuardRules{"keywords": {"words": []any{"Project Falcon"}}}
	for k, v := range extra {
		rules[k] = v
	}
	return withGuards(rules, keys)
}

func TestAttachmentContentIsInspected(t *testing.T) {
	f := newFixture(t, falconGuards(nil, nil))
	pdf := anthropicDoc(`{"type":"base64","media_type":"application/pdf","data":"` + b64(extracttest.MakePDF("Budget for Project Falcon")) + `"}`)
	res, body := f.do("POST", "/v1/messages", "sk-ant-x", pdf)
	if res.StatusCode != 422 || !strings.Contains(body, "keyword detected in a pdf attachment") || f.upstreamHits() != 0 {
		t.Fatalf("pdf: %d %s", res.StatusCode, body)
	}
	if g := f.lastGuard(); g != "keywords: blocked keyword [pdf]" {
		t.Errorf("guard = %q", g)
	}
	docx := `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"file","file":{"filename":"plan.docx",` +
		`"file_data":"data:application/vnd.openxmlformats-officedocument.wordprocessingml.document;base64,` + b64(extracttest.MakeDOCX("the project falcon plan")) + `"}}]}]}`
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", docx); res.StatusCode != 422 || !strings.Contains(body, "docx attachment") {
		t.Errorf("docx: %d %s", res.StatusCode, body)
	}
	xlsx := `{"model":"gpt-4o","input":[{"role":"user","content":[{"type":"input_file","filename":"q.xlsx","file_data":"` +
		b64(extracttest.MakeXLSX([]string{"Project Falcon"}, "x")) + `"}]}]}`
	if res, body := f.do("POST", "/v1/responses", "sk-c", xlsx); res.StatusCode != 422 || !strings.Contains(body, "xlsx attachment") {
		t.Errorf("xlsx: %d %s", res.StatusCode, body)
	}
	clean := anthropicDoc(`{"type":"base64","media_type":"application/pdf","data":"` + b64(extracttest.MakePDF("Nothing to see")) + `"}`)
	if res, body := f.do("POST", "/v1/messages", "sk-ant-x", clean); res.StatusCode != 200 || f.lastGuard() != "" {
		t.Errorf("clean pdf: %d %s %q", res.StatusCode, body, f.lastGuard())
	}
}

func TestTextAttachmentsAreMasked(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"keywords": {"words": []any{"falcon"}, "action": "mask"}}, nil))
	inline := anthropicDoc(`{"type":"text","media_type":"text/plain","data":"notes on falcon"}`)
	if res, _ := f.do("POST", "/v1/messages", "sk-ant-x", inline); res.StatusCode != 200 || !strings.Contains(f.last().body, `"data":"notes on [KEYWORD]"`) {
		t.Errorf("inline text: %d %s", res.StatusCode, f.last().body)
	}
	encoded := anthropicDoc(`{"type":"base64","media_type":"text/plain","data":"` + b64([]byte("csv,falcon,1")) + `"}`)
	f.do("POST", "/v1/messages", "sk-ant-x", encoded)
	var sent struct {
		Messages []struct {
			Content []struct {
				Source struct{ Data string }
			}
		}
	}
	_ = json.Unmarshal([]byte(f.last().body), &sent)
	got, _ := base64.StdEncoding.DecodeString(sent.Messages[0].Content[0].Source.Data)
	if string(got) != "csv,[KEYWORD],1" || f.lastGuard() != "keywords: masked keyword [text]" {
		t.Errorf("base64 text: %q %q", got, f.lastGuard())
	}
	// A PDF can't be rewritten: masked, the provider gets its text.
	pdf := anthropicDoc(`{"type":"base64","media_type":"application/pdf","data":"` + b64(extracttest.MakePDF("falcon")) + `"}`)
	if res, _ := f.do("POST", "/v1/messages", "sk-ant-x", pdf); res.StatusCode != 200 ||
		!strings.Contains(f.last().body, `"source":{"type":"text","media_type":"text/plain","data":"[PromptGate: this PDF file`) ||
		!strings.Contains(f.last().body, `[KEYWORD]"}`) || f.lastGuard() != "keywords: masked keyword [pdf]; attachments: logged rewritten_pdf [pdf]" {
		t.Errorf("pdf mask: %d %s %q", res.StatusCode, f.last().body, f.lastGuard())
	}
	// masked: block refuses it instead.
	f = newFixture(t, withGuards(config.GuardRules{"keywords": {"words": []any{"falcon"}, "action": "mask"}, "attachments": {"masked": "block"}}, nil))
	if res, body := f.do("POST", "/v1/messages", "sk-ant-x", pdf); res.StatusCode != 422 || !strings.Contains(body, "can't be rewritten") {
		t.Errorf("pdf masked block: %d %s", res.StatusCode, body)
	}
}

func TestAttachmentPolicies(t *testing.T) {
	png := anthropicDoc(`{"type":"base64","media_type":"image/png","data":"` + b64([]byte("\x89PNG\r\n\x1a\nxx")) + `"}`)
	// Default: unreadable attachments pass and are logged.
	f := newFixture(t, falconGuards(nil, nil))
	if res, _ := f.do("POST", "/v1/messages", "sk-ant-x", png); res.StatusCode != 200 || f.lastGuard() != "attachments: logged unreadable_image" {
		t.Errorf("default: %d %q", res.StatusCode, f.lastGuard())
	}
	// unreadable: block refuses what can't be read, remote URLs included.
	f = newFixture(t, falconGuards(config.GuardRules{"attachments": {"unreadable": "block"}}, nil))
	if res, body := f.do("POST", "/v1/messages", "sk-ant-x", png); res.StatusCode != 422 || !strings.Contains(body, "image attachment can't be inspected") {
		t.Errorf("unreadable block: %d %s", res.StatusCode, body)
	}
	url := `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x.test/a.png"}}]}]}`
	if res, body := f.do("POST", "/v1/chat/completions", "sk-c", url); res.StatusCode != 422 || !strings.Contains(body, "remote_url") {
		t.Errorf("remote url: %d %s", res.StatusCode, body)
	}
	// action: block refuses every attachment; a key can be exempted.
	f = newFixture(t, falconGuards(config.GuardRules{"attachments": {"action": "block"}},
		map[string]config.GuardRules{"open": {"attachments": {"action": "log"}}}))
	txt := anthropicDoc(`{"type":"text","media_type":"text/plain","data":"harmless"}`)
	if res, body := f.do("POST", "/v1/messages", "sk-ant-x", txt); res.StatusCode != 422 || !strings.Contains(body, "attachments are not allowed") {
		t.Errorf("block all: %d %s", res.StatusCode, body)
	}
	if res, body := f.do("POST", "/v1/messages", f.open, txt); res.StatusCode != 200 {
		t.Errorf("exempt key: %d %s", res.StatusCode, body)
	}
	// A tool's own "data" argument is not a file.
	tool := `{"model":"claude","max_tokens":5,"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"save","input":{"data":"x"}}]}]}`
	if res, body := f.do("POST", "/v1/messages", "sk-ant-x", tool); res.StatusCode != 200 {
		t.Errorf("tool data: %d %s", res.StatusCode, body)
	}
	// enabled: false lets attachments through unread.
	f = newFixture(t, falconGuards(config.GuardRules{"attachments": {"enabled": false}}, nil))
	pdf := anthropicDoc(`{"type":"base64","media_type":"application/pdf","data":"` + b64(extracttest.MakePDF("Project Falcon")) + `"}`)
	if res, _ := f.do("POST", "/v1/messages", "sk-ant-x", pdf); res.StatusCode != 200 {
		t.Errorf("disabled: %d", res.StatusCode)
	}
}
