// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package otlp

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var start = time.Date(2026, 11, 30, 12, 0, 0, 123456789, time.UTC)

func sample() []Span {
	return []Span{{Trace: TraceID{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, ID: SpanID{1, 1, 1, 1, 1, 1, 1, 1},
		Name: "chat gpt-5", Kind: KindServer, Start: start, End: start.Add(1500 * time.Millisecond), Status: StatusError,
		Message: "529", Attrs: []Attr{Str("m", "gpt-5"), Int("n", 300), Float("c", 0.5), Bool("s", true), List("l", []string{"a"})},
		Events: []SpanEvent{{Time: start, Name: "g"}}}}
}

// TestEncodeTracesGolden pins the protobuf the OpenTelemetry Collector
// accepted (TestCollector, collector v0.139.0): a change to the writer
// that alters the bytes shows here first.
func TestEncodeTracesGolden(t *testing.T) {
	got := hex.EncodeToString(EncodeTraces(Resource{Attrs: []Attr{Str("service.name", "pg")}}, Scope{Name: "pg", Version: "1"}, sample()))
	const want = "0ab9010a160a140a0c736572766963652e6e616d6512040a027067129e010a070a0270671201311292010a100102030405060708090a0b0c0d0e0f10120801010101010101012a0a63686174206770742d35300239154dc041ddd0ec1841157c289bddd0ec184a0c0a016d12070a056770742d354a080a016e120318ac024a0e0a0163120921000000000000e03f4a070a0173120210014a0c0a016c12072a050a030a01615a0c09154dc041ddd0ec181201677a0712033532391802"
	if got != want {
		t.Errorf("encoding changed:\n got %s\nwant %s", got, want)
	}
}

func TestExportRetriesAndGzips(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.URL.Path != "/v1/traces" || r.Header.Get("Content-Encoding") != "gzip" || r.Header.Get("Authorization") != "Bearer t" ||
			r.Header.Get("Content-Type") != "application/x-protobuf" {
			t.Errorf("request: %s %v", r.URL.Path, r.Header)
		}
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		zr, _ := gzip.NewReader(r.Body)
		b, _ := io.ReadAll(zr)
		mu.Lock()
		got = b
		mu.Unlock()
	}))
	defer srv.Close()
	e := New(Options{Endpoint: srv.URL + "/", Headers: map[string]string{"Authorization": "Bearer t"}, Backoff: time.Millisecond})
	for _, s := range sample() {
		e.Span(s)
	}
	e.Close(5 * time.Second)
	mu.Lock()
	defer mu.Unlock()
	if st := e.Stats(); st.Sent != 1 || calls.Load() != 2 || !bytes.Equal(got, EncodeTraces(Resource{}, Scope{}, sample())) {
		t.Errorf("stats %+v, calls %d", st, calls.Load())
	}
}

func TestExportGivesUp(t *testing.T) {
	for status, wantCalls := range map[int]int32{http.StatusBadRequest: 1, http.StatusTooManyRequests: 3} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(status)
		}))
		e := New(Options{Endpoint: srv.URL, Retries: 2, Backoff: time.Millisecond})
		e.Span(sample()[0])
		e.Close(5 * time.Second)
		srv.Close()
		if st := e.Stats(); st.Failed != 1 || st.Sent != 0 || calls.Load() != wantCalls {
			t.Errorf("%d: stats %+v, calls %d (want %d)", status, st, calls.Load(), wantCalls)
		}
	}
}

func TestExportDropsWhenFull(t *testing.T) {
	block := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-block }))
	defer srv.Close()
	defer close(block)
	e := New(Options{Endpoint: srv.URL, QueueSize: 2, BatchSize: 1, Retries: -1})
	for range 10 {
		e.Span(sample()[0]) // the first goes out and hangs; two queue; the rest drop
	}
	if st := e.Stats(); st.Dropped < 7 {
		t.Errorf("dropped %d of 10 with a queue of 2", st.Dropped)
	}
	go e.Close(10 * time.Millisecond)
}
