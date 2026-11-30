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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/netguard"
	"github.com/promptgate-ai/promptgate/internal/oauth"
)

// retryable are the methods repeated after a failed attempt: repeating
// them changes nothing the first attempt didn't.
var retryable = []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete}

// bufs are the copy buffers of streamed answers.
var bufs = sync.Pool{New: func() any { b := make([]byte, 32<<10); return &b }}

// retryBackoff is the pause before the n-th retry (n from 1).
var retryBackoff = func(n int) time.Duration { return time.Duration(n) * 100 * time.Millisecond }

// forward sends the request upstream and streams the answer back.
func (g *Gateway) forward(w http.ResponseWriter, r *http.Request, c *call, target string) {
	api := c.api
	if r.ContentLength > api.MaxRequestBytes {
		c.fail(w, http.StatusRequestEntityTooLarge, errTooLarge, "request body larger than %d bytes", api.MaxRequestBytes)
		return
	}
	gd, err := g.guards(r, c)
	if err != nil {
		c.fail(w, http.StatusInternalServerError, errGuard, "guardrail configuration error: %v", err)
		return
	}
	content := gd != nil && gd.set.Content()
	hasBody := r.Body != nil && r.Body != http.NoBody
	if content && hasBody && compressed(r.Header) && kindOf(withoutEncoding(r.Header), nil) != bodyOpaque {
		c.fail(w, http.StatusUnsupportedMediaType, errGuard, "a compressed request body can't be inspected by the guardrails — send it uncompressed")
		return
	}
	u, _ := url.Parse(target) // checked by joinTarget
	ctx, cancel := context.WithTimeout(r.Context(), api.Timeout.Std())
	defer cancel()

	attempts := 1
	if api.Retries > 0 && slices.Contains(retryable, r.Method) {
		attempts = 1 + api.Retries
	}
	var body io.Reader
	var replay []byte // the whole body, read once: to repeat it or to inspect it
	if hasBody {
		body = http.MaxBytesReader(w, r.Body, api.MaxRequestBytes)
		if attempts > 1 || content || api.OAuth != "" {
			if replay, err = io.ReadAll(body); err != nil {
				c.bodyError(w, err, api.MaxRequestBytes)
				return
			}
		}
	}
	if gd != nil {
		var ok bool
		if replay, ok = gd.request(w, c, r.Header, replay); !ok {
			return
		}
	}
	header := c.outHeaders(r)
	if content {
		header.Set("Accept-Encoding", "identity") // an answer the guardrails can read
	}
	var tok oauth.Token
	if api.OAuth != "" {
		if tok, err = g.token(ctx, api.OAuth); err != nil {
			c.err = err
			c.fail(w, http.StatusBadGateway, errOAuth, "%v", err)
			return
		}
		header.Set("Authorization", tok.Header())
	}
	if c.trace != nil { // the API's work belongs to PromptGate's span
		header.Set("traceparent", c.trace.Header(c.trace.Span))
		header.Del("tracestate")
		if c.trace.State != "" {
			header.Set("tracestate", c.trace.State)
		}
	}
	client := g.clients.get(api, c.snap.Config.Security.SSRF, u)
	send := func() (*http.Response, error) {
		if replay != nil {
			body = bytes.NewReader(replay)
		}
		req, err := http.NewRequestWithContext(ctx, r.Method, target, body)
		if err != nil {
			return nil, err
		}
		req.Header = header.Clone()
		if replay != nil {
			req.ContentLength = int64(len(replay))
		} else if body != nil {
			req.ContentLength = r.ContentLength
		}
		return client.Do(req)
	}

	var resp *http.Response
	for n := 0; n < attempts; n++ {
		if n > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(retryBackoff(n)):
			}
		}
		resp, err = send()
		if !again(ctx, resp, err) || n == attempts-1 {
			break
		}
		discard(resp)
	}
	// A 401 with an OAuth token: it was revoked or expired early. Renew
	// it once and send again — when the body can be sent again.
	if err == nil && resp.StatusCode == http.StatusUnauthorized && api.OAuth != "" && (replay != nil || !hasBody) {
		g.opts.Tokens.Invalidate(api.OAuth, tok)
		if renewed, terr := g.token(ctx, api.OAuth); terr == nil && renewed != tok {
			discard(resp)
			header.Set("Authorization", renewed.Header())
			resp, err = send()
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
	if gd != nil && r.Method != http.MethodHead && (content || gd.vault != nil) {
		if content && compressed(resp.Header) && kindOf(withoutEncoding(resp.Header), nil) != bodyOpaque {
			c.fail(w, http.StatusBadGateway, errGuard, "the API sent a compressed answer the guardrails can't read")
			return
		}
		if inspectable(resp.Header) {
			c.inspected(w, resp, gd)
			return
		}
	}
	copyResponseHeaders(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead {
		return
	}
	c.stream(w, resp, api.MaxResponseBytes)
}

// inspected reads the whole answer, runs the guardrails over it and
// sends what they leave.
func (c *call) inspected(w http.ResponseWriter, resp *http.Response, gd *guarded) {
	limit := c.api.MaxResponseBytes
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	switch {
	case err != nil:
		c.fail(w, http.StatusBadGateway, errUpstream, "the API broke off its answer")
		return
	case int64(len(b)) > limit:
		c.fail(w, http.StatusBadGateway, errResponseSize, "the API's answer is larger than %d bytes", limit)
		return
	}
	out, blocked := gd.answer(c, resp.Header, b)
	if blocked != "" {
		c.fail(w, http.StatusBadGateway, errGuard, "%s", blocked)
		return
	}
	copyResponseHeaders(w.Header(), resp.Header)
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(out)
}

// discard drains and closes an answer that won't be used, so its
// connection can be reused.
func discard(resp *http.Response) {
	if resp != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
	}
}

// token returns an OAuth connection's token for an API.
func (g *Gateway) token(ctx context.Context, name string) (oauth.Token, error) {
	if g.opts.Tokens == nil {
		return oauth.Token{}, errors.New("OAuth connections need the request log (logging.store), which is off")
	}
	t, err := g.opts.Tokens.Token(ctx, name)
	if errors.Is(err, oauth.ErrNotConnected) || errors.Is(err, oauth.ErrNeedsReconnect) {
		err = fmt.Errorf("%w — connect it with: promptgate oauth connect %s", err, name)
	}
	return t, err
}

// compressed reports a Content-Encoding other than identity.
func compressed(h http.Header) bool {
	enc := h.Get("Content-Encoding")
	return enc != "" && !strings.EqualFold(enc, "identity")
}

func withoutEncoding(h http.Header) http.Header {
	return http.Header{"Content-Type": h.Values("Content-Type")}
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
	bp := bufs.Get().(*[]byte)
	defer bufs.Put(bp)
	buf := *bp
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
