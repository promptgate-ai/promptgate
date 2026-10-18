// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

const fakeAWS = "AKIAQ7XVB2MKP9TZL4WR"

func TestSecretsInToolResultsBlock(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"secrets": {}}, nil))
	// Claude Code read a .env file; its contents come back as a tool result.
	body := `{"model":"claude","max_tokens":5,"messages":[` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Read","input":{"path":".env"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"AWS_ACCESS_KEY_ID=` + fakeAWS + `\nDEBUG=1"}]}]}`
	res, out := f.do("POST", "/v1/messages", "sk-ant-x", body)
	if res.StatusCode != 422 || !strings.Contains(out, "secrets: aws access key detected") || f.upstreamHits() != 0 {
		t.Fatalf("%d %s", res.StatusCode, out)
	}
	if g := f.lastGuard(); g != "secrets: blocked aws_access_key" {
		t.Errorf("guard = %q", g)
	}
	// The matched value never reaches the log or the client.
	if strings.Contains(out, fakeAWS) || strings.Contains(f.lastGuard(), fakeAWS) {
		t.Error("secret value leaked")
	}
}

func TestSecretsMaskedInMessagesAndFiles(t *testing.T) {
	f := newFixture(t, withGuards(config.GuardRules{"secrets": {"action": "mask"}}, nil))
	env := base64.StdEncoding.EncodeToString([]byte("DATABASE_URL=postgres://app:Xq7vB2mKp9@db/app\nKEY=" + fakeAWS + "\n"))
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":[` +
		`{"type":"text","text":"why does this fail? key ` + fakeAWS + `"},` +
		`{"type":"file","file":{"filename":".env","file_data":"data:text/plain;base64,` + env + `"}}]}]}`
	if res, out := f.do("POST", "/v1/chat/completions", "sk-c", body); res.StatusCode != 200 {
		t.Fatalf("%d %s", res.StatusCode, out)
	}
	sent := f.last().body
	if strings.Contains(sent, fakeAWS) || !strings.Contains(sent, "key [AWS_ACCESS_KEY]") {
		t.Errorf("message not masked: %s", sent)
	}
	var req struct {
		Messages []struct {
			Content []struct {
				File struct {
					FileData string `json:"file_data"`
				} `json:"file"`
			} `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal([]byte(sent), &req)
	data := strings.TrimPrefix(req.Messages[0].Content[1].File.FileData, "data:text/plain;base64,")
	file, _ := base64.StdEncoding.DecodeString(data)
	if string(file) != "DATABASE_URL=postgres://app:[URL_CREDENTIALS]@db/app\nKEY=[AWS_ACCESS_KEY]\n" {
		t.Errorf("file = %q", file)
	}
	if g := f.lastGuard(); g != "secrets: masked aws_access_key; secrets: masked aws_access_key [text]; secrets: masked url_credentials [text]" {
		t.Errorf("guard = %q", g)
	}
}
