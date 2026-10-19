// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package restore

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// BenchmarkStreamEvent is the cost per streamed event, with a token
// split over four events now and then.
func BenchmarkStreamEvent(b *testing.B) {
	deltas := strings.Fields("Sure , I wrote to [[ EMAIL _001 ]] and the team .")
	stream := []byte(openAIStream(deltas, false))
	events := strings.Count(string(stream), "\n\n")
	b.SetBytes(int64(len(stream)))
	b.ReportAllocs()
	for b.Loop() {
		rec := httptest.NewRecorder()
		rec.Header().Set("Content-Type", "text/event-stream")
		w := NewWriter(rec, testVault).(*Writer)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(stream)
		_ = w.Close()
	}
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*events), "ns/event")
}
