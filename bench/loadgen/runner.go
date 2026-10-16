// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package loadgen is a small closed-loop HTTP load generator built for
// measuring gateway overhead: N workers issue requests back to back and
// record total latency plus time to the first body byte (which, for a
// streamed response, is the time to the first token).
package loadgen

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Config describes one load run. Either Duration or Requests bounds it.
type Config struct {
	URL         string
	Method      string
	Body        []byte
	Header      http.Header
	Concurrency int
	Duration    time.Duration
	Requests    int
	Warmup      int
	Timeout     time.Duration
}

// Result aggregates one run.
type Result struct {
	Requests int           `json:"requests"`
	Errors   int           `json:"errors"`
	Status   map[int]int   `json:"status"`
	Elapsed  time.Duration `json:"elapsed_ns"`
	RPS      float64       `json:"rps"`
	Latency  Summary       `json:"latency"`
	TTFB     Summary       `json:"ttfb"`
}

type sample struct {
	status       int
	ttfb, total  time.Duration
	transportErr bool
}

func (c *Config) validate() error {
	switch {
	case c.URL == "":
		return errors.New("loadgen: URL is required")
	case c.Concurrency < 1:
		return errors.New("loadgen: concurrency must be >= 1")
	case c.Duration <= 0 && c.Requests <= 0:
		return errors.New("loadgen: set Duration or Requests")
	}
	if c.Method == "" {
		c.Method = http.MethodPost
	}
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	return nil
}

// NewClient returns a client whose pool keeps one idle keep-alive
// connection per worker, so connection setup never pollutes samples.
func NewClient(cfg Config) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = cfg.Concurrency * 2
	tr.MaxIdleConnsPerHost = cfg.Concurrency * 2
	tr.DisableCompression = true
	return &http.Client{Transport: tr, Timeout: cfg.Timeout}
}

// Run executes the load described by cfg.
func Run(ctx context.Context, cfg Config) (Result, error) {
	if err := cfg.validate(); err != nil {
		return Result{}, err
	}
	client := NewClient(cfg)
	defer client.CloseIdleConnections()

	for i := 0; i < cfg.Warmup; i++ {
		if s := do(ctx, client, cfg); s.transportErr && ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
	}

	runCtx := ctx
	if cfg.Duration > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, cfg.Duration)
		defer cancel()
	}

	var issued atomic.Int64
	results := make([][]sample, cfg.Concurrency)
	var wg sync.WaitGroup
	start := time.Now()
	for w := 0; w < cfg.Concurrency; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for runCtx.Err() == nil {
				if cfg.Requests > 0 && issued.Add(1) > int64(cfg.Requests) {
					return
				}
				s := do(runCtx, client, cfg)
				if s.transportErr && runCtx.Err() != nil {
					return // cut off by the deadline, not a real failure
				}
				results[w] = append(results[w], s)
			}
		}(w)
	}
	wg.Wait()
	return aggregate(results, time.Since(start)), nil
}

func do(ctx context.Context, client *http.Client, cfg Config) sample {
	req, err := http.NewRequestWithContext(ctx, cfg.Method, cfg.URL, bytes.NewReader(cfg.Body))
	if err != nil {
		return sample{transportErr: true}
	}
	req.Header = cfg.Header.Clone()
	start := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return sample{transportErr: true}
	}
	defer res.Body.Close()
	var one [1]byte
	_, err = io.ReadFull(res.Body, one[:])
	ttfb := time.Since(start)
	if err == nil {
		_, err = io.Copy(io.Discard, res.Body)
	}
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return sample{transportErr: true}
	}
	return sample{status: res.StatusCode, ttfb: ttfb, total: time.Since(start)}
}

func aggregate(perWorker [][]sample, elapsed time.Duration) Result {
	res := Result{Status: map[int]int{}, Elapsed: elapsed}
	var lat, ttfb []time.Duration
	for _, samples := range perWorker {
		for _, s := range samples {
			res.Requests++
			if s.transportErr {
				res.Errors++
				res.Status[0]++
				continue
			}
			res.Status[s.status]++
			if s.status >= 400 {
				res.Errors++
				continue
			}
			lat = append(lat, s.total)
			ttfb = append(ttfb, s.ttfb)
		}
	}
	if elapsed > 0 {
		res.RPS = float64(res.Requests) / elapsed.Seconds()
	}
	res.Latency, res.TTFB = Summarize(lat), Summarize(ttfb)
	return res
}

// String renders a compact human-readable report.
func (r Result) String() string {
	ms := func(d time.Duration) string { return fmt.Sprintf("%.2fms", float64(d)/float64(time.Millisecond)) }
	row := func(name string, s Summary) string {
		return fmt.Sprintf("  %-8s p50 %-9s p90 %-9s p99 %-9s max %s\n", name, ms(s.P50), ms(s.P90), ms(s.P99), ms(s.Max))
	}
	return fmt.Sprintf("requests %d  errors %d  rps %.1f  status %v\n", r.Requests, r.Errors, r.RPS, r.Status) +
		row("latency", r.Latency) + row("ttfb", r.TTFB)
}
