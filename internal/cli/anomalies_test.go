// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/store"
)

func TestAnomaliesCommand(t *testing.T) {
	h := newHarness(t, nil)
	_, stop := gateway(t, h, "")
	stop()
	if code := h.run("anomalies"); code != 0 || !strings.Contains(h.out.String(), "No anomalies") {
		t.Fatalf("empty: %s %s", h.out, h.err)
	}
	path, err := h.app.logPath(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Open(path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-10 * time.Minute).Truncate(5 * time.Minute)
	for _, a := range []store.Anomaly{
		{Bucket: at, Endpoint: "faq", Signal: "error_rate", Value: 0.6, Median: 0.05, Threshold: 0.23, Requests: 10},
		{Bucket: at, Endpoint: "faq", Signal: "latency_p95", Value: 4, Median: 0.8, Threshold: 1.2, Requests: 10},
	} {
		if isNew, err := w.RecordAnomaly(a); err != nil || !isNew {
			t.Fatal(err)
		}
	}
	if isNew, _ := w.RecordAnomaly(store.Anomaly{Bucket: at, Endpoint: "faq", Signal: "error_rate"}); isNew {
		t.Error("the same window is recorded once")
	}
	w.Close()
	if code := h.run("anomalies"); code != 0 {
		t.Fatal(h.err)
	}
	out := h.out.String()
	if !strings.Contains(out, "error_rate") || !strings.Contains(out, "60.0 %") || !strings.Contains(out, "4.00s") {
		t.Errorf("table:\n%s", out)
	}
	if code := h.run("anomalies", "--json", "--since", "1m"); code != 0 || strings.TrimSpace(h.out.String()) != "[]" {
		t.Errorf("since: %s", h.out)
	}
}
