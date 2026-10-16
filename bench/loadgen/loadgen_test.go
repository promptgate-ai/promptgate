// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package loadgen

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/bench/mockllm"
)

func TestSummarize(t *testing.T) {
	var in []time.Duration
	for i := 100; i >= 1; i-- { // reversed on purpose: Summarize must sort
		in = append(in, time.Duration(i)*time.Millisecond)
	}
	s := Summarize(in)
	checks := map[string][2]time.Duration{
		"min": {s.Min, 1 * time.Millisecond}, "p50": {s.P50, 50 * time.Millisecond},
		"p90": {s.P90, 90 * time.Millisecond}, "p99": {s.P99, 99 * time.Millisecond},
		"max": {s.Max, 100 * time.Millisecond}, "mean": {s.Mean, 50500 * time.Microsecond},
	}
	for name, c := range checks {
		if c[0] != c[1] {
			t.Errorf("%s = %v, want %v", name, c[0], c[1])
		}
	}
	if (Summarize(nil) != Summary{}) {
		t.Error("empty input must yield zero Summary")
	}
	if one := Summarize([]time.Duration{7}); one.P99 != 7 || one.P50 != 7 {
		t.Errorf("single sample summary = %+v", one)
	}
}

func TestValidate(t *testing.T) {
	cases := []Config{
		{Concurrency: 1, Requests: 1},
		{URL: "http://x", Requests: 1},
		{URL: "http://x", Concurrency: 1},
	}
	for i, c := range cases {
		if err := c.validate(); err == nil {
			t.Errorf("case %d: expected error", i)
		}
	}
	ok := Config{URL: "http://x", Concurrency: 1, Requests: 1}
	if err := ok.validate(); err != nil || ok.Method != http.MethodPost || ok.Timeout == 0 {
		t.Errorf("defaults not applied: %+v err=%v", ok, err)
	}
}

func TestRunRequestBudget(t *testing.T) {
	// A fixed first-token delay keeps samples measurable on coarse clocks (Windows).
	srv := httptest.NewServer(mockllm.New(mockllm.Options{Chunks: 3, FirstTokenDelay: 2 * time.Millisecond}))
	defer srv.Close()
	res, err := Run(context.Background(), Config{
		URL: srv.URL + "/v1/chat/completions", Body: []byte(`{"stream":true}`),
		Concurrency: 4, Requests: 40, Warmup: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 40 || res.Errors != 0 || res.Status[200] != 40 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.TTFB.P50 > res.Latency.P50 || res.Latency.Min < 2*time.Millisecond {
		t.Errorf("ttfb %v must be <= latency %v, and latency must include the 2ms delay (min %v)",
			res.TTFB.P50, res.Latency.P50, res.Latency.Min)
	}
	if !strings.Contains(res.String(), "requests 40") {
		t.Errorf("report missing count: %s", res)
	}
}

func TestRunDurationAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	res, err := Run(context.Background(), Config{URL: srv.URL, Concurrency: 2, Duration: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests == 0 || res.Errors != res.Requests || res.Status[429] != res.Requests {
		t.Fatalf("all requests must count as errors: %+v", res)
	}
	if res.Latency.P50 != 0 {
		t.Error("failed requests must not enter latency stats")
	}
}

func TestRunTransportError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close() // nothing listens any more
	res, err := Run(context.Background(), Config{URL: url, Concurrency: 1, Requests: 3})
	if err != nil {
		t.Fatal(err)
	}
	if res.Errors != 3 || res.Status[0] != 3 {
		t.Fatalf("transport errors not counted: %+v", res)
	}
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	if _, err := Run(context.Background(), Config{}); err == nil {
		t.Fatal("expected validation error")
	}
}
