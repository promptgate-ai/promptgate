// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCollector sends spans to a real OpenTelemetry Collector and reads
// back what it understood. It runs when PROMPTGATE_OTLP_COLLECTOR names
// the collector's OTLP/HTTP endpoint and PROMPTGATE_OTLP_OUT the file
// its file exporter writes (scripts/otlp-collector.sh sets both up).
func TestCollector(t *testing.T) {
	endpoint, out := os.Getenv("PROMPTGATE_OTLP_COLLECTOR"), os.Getenv("PROMPTGATE_OTLP_OUT")
	if endpoint == "" || out == "" {
		t.Skip("no collector: set PROMPTGATE_OTLP_COLLECTOR and PROMPTGATE_OTLP_OUT")
	}
	for _, proto := range []string{Protobuf, JSON} {
		start := time.Date(2026, 11, 30, 12, 0, 0, 123456789, time.UTC)
		tid := TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
		mark := "check-" + strings.ReplaceAll(proto, "/", "-")
		e := New(Options{Endpoint: endpoint, Protocol: proto, Headers: map[string]string{"X-Test": "1"},
			Resource: Resource{Attrs: []Attr{Str("service.name", "promptgate"), Str("test.mark", mark)}},
			Scope:    Scope{Name: "promptgate", Version: "test"}})
		e.Span(Span{Trace: tid, ID: SpanID{1, 1, 1, 1, 1, 1, 1, 1}, Name: "chat gpt-5", Kind: KindServer,
			Start: start, End: start.Add(1500 * time.Millisecond), Status: StatusError, Message: "provider answered 529",
			Attrs: []Attr{Str("gen_ai.request.model", "gpt-5"), Int("gen_ai.usage.input_tokens", 1234567890123),
				Float("promptgate.cost_usd", 0.0125), Bool("promptgate.stream", true), Attr{"promptgate.fallbacks", []string{"a", "b"}},
				Str("empty", "")},
			Events: []SpanEvent{{Time: start.Add(time.Millisecond), Name: "guardrail", Attrs: []Attr{Str("guard", "pii")}}}})
		e.Span(Span{Trace: tid, ID: SpanID{2, 2, 2, 2, 2, 2, 2, 2}, Parent: SpanID{1, 1, 1, 1, 1, 1, 1, 1},
			Name: "POST openai", Kind: KindClient, Start: start, End: start.Add(time.Second)})
		e.Close(5 * time.Second)
		if st := e.Stats(); st.Sent != 2 || st.Failed != 0 {
			t.Fatalf("%s: %+v", proto, st)
		}
		spans := waitForSpans(t, out, mark)
		root, child := spans["0101010101010101"], spans["0202020202020202"]
		if root == nil || child == nil {
			t.Fatalf("%s: spans %v", proto, spans)
		}
		attrs := map[string]any{}
		for _, a := range root["attributes"].([]any) {
			kv := a.(map[string]any)
			attrs[kv["key"].(string)] = kv["value"]
		}
		want := map[string]string{
			"gen_ai.request.model":      `{"stringValue":"gpt-5"}`,
			"gen_ai.usage.input_tokens": `{"intValue":"1234567890123"}`,
			"promptgate.cost_usd":       `{"doubleValue":0.0125}`,
			"promptgate.stream":         `{"boolValue":true}`,
			"promptgate.fallbacks":      `{"arrayValue":{"values":[{"stringValue":"a"},{"stringValue":"b"}]}}`,
		}
		for k, v := range want {
			if got, _ := json.Marshal(attrs[k]); string(got) != v {
				t.Errorf("%s: %s = %s, want %s", proto, k, got, v)
			}
		}
		st, _ := json.Marshal(root["status"])
		if root["traceId"] != "0102030405060708090a0b0c0d0e0f10" || root["name"] != "chat gpt-5" || root["kind"] != 2.0 ||
			root["startTimeUnixNano"] != "1796040000123456789" || root["endTimeUnixNano"] != "1796040001623456789" ||
			string(st) != `{"code":2,"message":"provider answered 529"}` || len(root["events"].([]any)) != 1 ||
			child["parentSpanId"] != "0101010101010101" || child["kind"] != 3.0 {
			t.Errorf("%s: root %v\nchild %v", proto, root, child)
		}
	}
}

// waitForSpans reads the collector's output until the spans of the
// resource marked mark arrive, by span id.
func waitForSpans(t *testing.T, path, mark string) map[string]map[string]any {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		found := map[string]map[string]any{}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			if !strings.Contains(sc.Text(), mark) {
				continue
			}
			var doc struct {
				ResourceSpans []struct {
					ScopeSpans []struct {
						Spans []map[string]any `json:"spans"`
					} `json:"scopeSpans"`
				} `json:"resourceSpans"`
			}
			_ = json.Unmarshal(sc.Bytes(), &doc)
			for _, rs := range doc.ResourceSpans {
				for _, ss := range rs.ScopeSpans {
					for _, s := range ss.Spans {
						found[s["spanId"].(string)] = s
					}
				}
			}
		}
		f.Close()
		if len(found) >= 2 {
			return found
		}
	}
	t.Fatalf("no spans marked %s in %s", mark, path)
	return nil
}
