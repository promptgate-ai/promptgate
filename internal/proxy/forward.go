// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package proxy forwards one request to an upstream provider and streams
// the response back without buffering it.
package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// ProviderHeader names the provider that served a response.
const ProviderHeader = "X-Promptgate-Provider"

// Target is everything needed to forward one request.
type Target struct {
	Provider *catalog.Provider
	// Path is appended to the provider's base URL, e.g. "/chat/completions".
	Path string
	// RawQuery is forwarded unchanged.
	RawQuery string
	Body     []byte
	// APIKey is sent with Auth; empty sends no credential.
	APIKey string
	Auth   catalog.AuthScheme
	// OnResponse, when set, is called with the upstream response headers
	// and may return a writer that receives a copy of every body chunk
	// (e.g. a usage tap). It runs on the request goroutine; keep it cheap.
	OnResponse func(http.Header) io.Writer
	// Retry, when set, is asked about the upstream status before anything
	// is written to the client. If it returns true the response is
	// discarded and Forward returns ErrRetryable, so the caller can try
	// another upstream.
	Retry func(status int) bool
}

// Result describes a forwarded exchange, for logging and metrics.
type Result struct {
	Status   int
	Bytes    int64
	TTFB     time.Duration // time to first response byte from upstream
	Duration time.Duration
}

// ErrUpstream wraps transport failures before any response byte reached
// the client; callers turn it into a 502.
var ErrUpstream = errors.New("upstream unreachable")

// ErrRetryable means the upstream answered with a status Target.Retry
// asked to skip; nothing was written to the client.
var ErrRetryable = errors.New("upstream status triggers a fallback")

// Forwarder sends requests through a shared connection pool.
type Forwarder struct {
	pool *Pool
	bufs sync.Pool
}

// NewForwarder returns a Forwarder using pool.
func NewForwarder(pool *Pool) *Forwarder {
	return &Forwarder{pool: pool, bufs: sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}}
}

// Forward proxies r to t and writes the upstream response to w. Response
// bytes are flushed as they arrive, so streamed tokens reach the client
// with no added delay.
func (f *Forwarder) Forward(w http.ResponseWriter, r *http.Request, t Target) (Result, error) {
	start := time.Now()
	u, err := url.Parse(t.Provider.BaseURL + t.Path)
	if err != nil {
		return Result{}, err
	}
	u.RawQuery = t.RawQuery

	ctx, cancel := context.WithTimeout(r.Context(), t.Provider.Timeout)
	defer cancel()
	out, err := http.NewRequestWithContext(ctx, r.Method, u.String(), bytes.NewReader(t.Body))
	if err != nil {
		return Result{}, err
	}
	copyRequestHeaders(out.Header, r.Header)
	for k, v := range t.Provider.Headers {
		if out.Header.Get(k) == "" { // client-sent values (e.g. anthropic-version) win
			out.Header.Set(k, v)
		}
	}
	setAuth(out.Header, t.Auth, t.APIKey)
	out.ContentLength = int64(len(t.Body))

	res, err := f.pool.Client(u.Scheme + "://" + u.Host).Do(out)
	if err != nil {
		return Result{}, errors.Join(ErrUpstream, err)
	}
	defer res.Body.Close()
	ttfb := time.Since(start)
	if t.Retry != nil && t.Retry(res.StatusCode) {
		// Drain a little so the connection can be reused; error bodies are
		// small, and a large one isn't worth reading.
		_, _ = io.CopyN(io.Discard, res.Body, 64<<10)
		return Result{Status: res.StatusCode, TTFB: ttfb, Duration: time.Since(start)}, ErrRetryable
	}

	copyResponseHeaders(w.Header(), res.Header)
	w.Header().Set(ProviderHeader, t.Provider.Name)
	w.WriteHeader(res.StatusCode)
	var tap io.Writer
	if t.OnResponse != nil {
		tap = t.OnResponse(res.Header)
	}
	n, err := f.copy(w, res, tap)
	return Result{Status: res.StatusCode, Bytes: n, TTFB: ttfb, Duration: time.Since(start)}, err
}

// copy streams the body; it flushes after every read for event streams
// and unknown-length bodies, and lets net/http buffer the rest.
func (f *Forwarder) copy(w http.ResponseWriter, res *http.Response, tap io.Writer) (int64, error) {
	bp := f.bufs.Get().(*[]byte)
	defer f.bufs.Put(bp)
	buf := *bp
	flush := res.ContentLength < 0 || strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream")
	rc := http.NewResponseController(w)
	var total int64
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return total, werr // client went away
			}
			total += int64(n)
			if flush {
				_ = rc.Flush()
			}
			if tap != nil {
				_, _ = tap.Write(buf[:n]) // after the client got the bytes
			}
		}
		if rerr == io.EOF {
			return total, nil
		}
		if rerr != nil {
			return total, rerr
		}
	}
}

func setAuth(h http.Header, scheme catalog.AuthScheme, key string) {
	if key == "" {
		return
	}
	switch scheme {
	case catalog.AuthBearer:
		h.Set("Authorization", "Bearer "+key)
	case catalog.AuthXAPIKey:
		h.Set("X-Api-Key", key)
	}
}
