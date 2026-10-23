// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// retryable are the methods repeated after a failed attempt: repeating
// them changes nothing the first attempt didn't.
var retryable = []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete}

// retryBackoff is the pause before the n-th retry (n from 1).
var retryBackoff = func(n int) time.Duration { return time.Duration(n) * 100 * time.Millisecond }

// forward sends the request upstream and streams the answer back.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, c *call, target string) {
	api := c.api
	if r.ContentLength > api.MaxRequestBytes {
		c.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, "request body larger than %d bytes", api.MaxRequestBytes)
		return
	}
	u, _ := url.Parse(target) // checked by joinTarget
	ctx, cancel := context.WithTimeout(r.Context(), api.Timeout.Std())
	defer cancel()

	attempts := 1
	var body io.Reader = http.MaxBytesReader(w, r.Body, api.MaxRequestBytes)
	var replay []byte
	if api.Retries > 0 && slices.Contains(retryable, r.Method) {
		// Repeating needs the body again: read it once, within the cap.
		b, err := io.ReadAll(body)
		if err != nil {
			c.bodyError(w, err, api.MaxRequestBytes)
			return
		}
		replay, attempts = b, 1+api.Retries
	}
	if r.ContentLength == 0 && r.Body == http.NoBody {
		body = nil
	}
	header := c.outHeaders(r)
	client := g.clients.get(api, c.snap.Config.Security.SSRF, u)

	var resp *http.Response
	var err error
	for n := 0; n < attempts; n++ {
		if n > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(retryBackoff(n)):
			}
		}
		if replay != nil {
			body = bytes.NewReader(replay)
		}
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, r.Method, target, body)
		if err != nil {
			break
		}
		req.Header = header.Clone()
		if replay != nil {
			req.ContentLength = int64(len(replay))
		} else if body != nil {
			req.ContentLength = r.ContentLength
		}
		resp, err = client.Do(req)
		if !again(ctx, resp, err) || n == attempts-1 {
			break
		}
		if resp != nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
		}
	}
	if err != nil {
		c.upstreamError(ctx, w, err, api.MaxRequestBytes)
		return
	}
	defer resp.Body.Close()
	c.ttfb = time.Since(c.start)
	if resp.ContentLength > api.MaxResponseBytes {
		c.fail(w, http.StatusBadGateway, errResponseSize, "the API's answer is larger than %d bytes", api.MaxResponseBytes)
		return
	}
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	c.stream(w, resp, api.MaxResponseBytes)
}

// again reports whether an attempt failed in a way worth repeating: no
// connection, or a 502, 503 or 504 — not a timeout of the whole call,
// not a refused destination.
func again(ctx context.Context, resp *http.Response, err error) bool {
	if err != nil {
		return ctx.Err() == nil && !netguard.IsBlocked(err)
	}
	switch resp.StatusCode {
	case http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// stream copies the answer, flushing as it arrives for event streams
// and answers of unknown length. Past the cap the connection is cut:
// the status is already sent, so the caller sees a truncated body.
func (c *call) stream(w http.ResponseWriter, resp *http.Response, limit int64) {
	flush := resp.ContentLength < 0 || strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	rc := http.NewResponseController(w)
	buf := make([]byte, 32<<10)
	var total int64
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if total += int64(n); total > limit {
				c.err = fmt.Errorf("%s: the answer passed %d bytes and was cut off", errResponseSize, limit)
				panic(http.ErrAbortHandler)
			}
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flush {
				_ = rc.Flush()
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.err = fmt.Errorf("%s: the API broke off its answer: %w", errUpstream, err)
				panic(http.ErrAbortHandler) // so does the answer
			}
			return
		}
	}
}

func (c *call) bodyError(w http.ResponseWriter, err error, limit int64) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		c.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, "request body larger than %d bytes", limit)
		return
	}
	c.fail(w, http.StatusBadRequest, errBadRequest, "reading the request body: %v", err)
}

func (c *call) upstreamError(ctx context.Context, w http.ResponseWriter, err error, limit int64) {
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		c.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, "request body larger than %d bytes", limit)
	case netguard.IsBlocked(err):
		var b *netguard.BlockedError
		errors.As(err, &b)
		c.err = b // the metrics count refused destinations
		c.fail(w, http.StatusBadGateway, errSSRF, "%s — allow it with private: true on the API or security.ssrf.allow", b.Error())
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		c.fail(w, http.StatusGatewayTimeout, errTimeout, "the API did not answer in time")
	case ctx.Err() != nil:
		// The caller went away; nobody reads an answer.
		c.err = errCanceled
	default:
		c.fail(w, http.StatusBadGateway, errUpstream, "the API is unreachable")
	}
}
