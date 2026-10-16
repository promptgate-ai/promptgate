// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

func TestParse(t *testing.T) {
	file := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(file, []byte(`{"a":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, asJSON, err := parse([]string{"-url", "http://x", "-n", "5", "-c", "3",
		"-H", "Authorization: Bearer k", "-body-file", file, "-json"})
	if err != nil {
		t.Fatal(err)
	}
	if !asJSON || cfg.Requests != 5 || cfg.Duration != 0 || cfg.Concurrency != 3 {
		t.Errorf("flags not applied: %+v", cfg)
	}
	if cfg.Header.Get("Authorization") != "Bearer k" || cfg.Header.Get("Content-Type") != "application/json" {
		t.Errorf("headers = %v", cfg.Header)
	}
	if string(cfg.Body) != `{"a":1}` {
		t.Errorf("body = %s", cfg.Body)
	}
}

func TestParseErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"-url", "http://x", "-H", "no-colon"},
		{"-url", "http://x", "-body-file", "/does/not/exist"},
	} {
		if _, _, err := parse(args); err == nil {
			t.Errorf("args %v: expected error", args)
		}
	}
}

func TestRunEndToEnd(t *testing.T) {
	srv := httptest.NewServer(mockllm.New(mockllm.DefaultOptions()))
	defer srv.Close()
	url := srv.URL + "/v1/chat/completions"

	var text bytes.Buffer
	if err := run(context.Background(), []string{"-url", url, "-n", "10", "-warmup", "0", "-body", "{}"}, &text); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text.String(), "requests 10") {
		t.Errorf("text report = %s", text.String())
	}

	var js bytes.Buffer
	if err := run(context.Background(), []string{"-url", url, "-n", "4", "-json"}, &js); err != nil {
		t.Fatal(err)
	}
	var got struct{ Requests int }
	if err := json.Unmarshal(js.Bytes(), &got); err != nil || got.Requests != 4 {
		t.Errorf("json report = %s (err %v)", js.String(), err)
	}
}
