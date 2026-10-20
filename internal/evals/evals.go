// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package evals reads an endpoint's test cases (evals/<endpoint>.yaml)
// and checks answers against them — for `promptgate eval` and the web
// UI alike.
package evals

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// File is evals/<endpoint>.yaml: cases sent to the endpoint and what
// their answers must satisfy.
type File struct {
	Cases []Case `yaml:"cases"`
}

// Case is one request and its expectations.
type Case struct {
	Name      string           `yaml:"name"`
	Variables map[string]any   `yaml:"variables"`
	Messages  []map[string]any `yaml:"messages"`
	Expect    Expect           `yaml:"expect"`
}

// Expect is what an answer must satisfy.
type Expect struct {
	Status          int             `yaml:"status"` // default 200
	Contains        []string        `yaml:"contains"`
	NotContains     []string        `yaml:"not_contains"`
	Matches         string          `yaml:"matches"`
	MaxLatency      config.Duration `yaml:"max_latency"`
	MaxOutputTokens int64           `yaml:"max_output_tokens"`
}

// Outcome is what a case's request got.
type Outcome struct {
	Status  int
	Answer  string
	Latency time.Duration
	Output  int64 // output tokens
}

// Path is where an endpoint's cases live: evals/ next to the config.
func Path(configPath, endpoint string) string {
	return filepath.Join(filepath.Dir(configPath), "evals", endpoint+".yaml")
}

// Read loads and checks a cases file.
func Read(path string) ([]Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Cases) == 0 {
		return nil, fmt.Errorf("%s: no cases", path)
	}
	for i, c := range f.Cases {
		if c.Name == "" {
			f.Cases[i].Name = fmt.Sprintf("case %d", i+1)
		}
		if c.Expect.Matches != "" {
			if _, err := regexp.Compile(c.Expect.Matches); err != nil {
				return nil, fmt.Errorf("%s: %s: matches: %w", path, f.Cases[i].Name, err)
			}
		}
	}
	return f.Cases, nil
}

// Body is the request a case sends to its endpoint.
func (c Case) Body() ([]byte, error) {
	req := map[string]any{}
	if c.Variables != nil {
		req["variables"] = c.Variables
	}
	if c.Messages != nil {
		req["messages"] = c.Messages
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Name, err)
	}
	return b, nil
}

// Check lists every expectation the outcome misses.
func (e Expect) Check(o Outcome) []string {
	var p []string
	want := e.Status
	if want == 0 {
		want = 200
	}
	if o.Status != want {
		p = append(p, fmt.Sprintf("status %d, want %d: %s", o.Status, want, o.Answer))
	}
	low := strings.ToLower(o.Answer)
	for _, s := range e.Contains {
		if !strings.Contains(low, strings.ToLower(s)) {
			p = append(p, fmt.Sprintf("missing %q", s))
		}
	}
	for _, s := range e.NotContains {
		if strings.Contains(low, strings.ToLower(s)) {
			p = append(p, fmt.Sprintf("contains %q", s))
		}
	}
	if e.Matches != "" && !regexp.MustCompile(e.Matches).MatchString(o.Answer) {
		p = append(p, "does not match "+e.Matches)
	}
	if e.MaxLatency > 0 && o.Latency > e.MaxLatency.Std() {
		p = append(p, fmt.Sprintf("took %s, max %s", o.Latency.Round(time.Millisecond), e.MaxLatency))
	}
	if e.MaxOutputTokens > 0 && o.Output > e.MaxOutputTokens {
		p = append(p, fmt.Sprintf("%d output tokens, max %d", o.Output, e.MaxOutputTokens))
	}
	return p
}

// AnswerText reads the answer of an OpenAI or Anthropic response, or an
// error message.
func AnswerText(body []byte) string {
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Type, Text string
		} `json:"content"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &r) != nil {
		return ""
	}
	if len(r.Choices) > 0 {
		return r.Choices[0].Message.Content
	}
	var b strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() == 0 && r.Error != nil {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(r.Error, &e)
		return e.Message
	}
	return b.String()
}
