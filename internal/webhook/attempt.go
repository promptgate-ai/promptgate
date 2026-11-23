// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package webhook

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/netguard"
	"github.com/promptgate-ai/promptgate/internal/ops"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// MaxAttempts is how often a delivery is tried before it fails.
const MaxAttempts = 10

// backoff is the wait after each failed attempt: about two days in all,
// so a receiver offline for a day gets every event once it's back.
var backoff = []time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute, 30 * time.Minute,
	time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// keepResponse is how much of a receiver's answer is stored.
const keepResponse = 2048

// retryAfter is the wait after the attempt-th failure, ±10 % so many
// deliveries that failed together don't all return at once.
func retryAfter(attempt int) time.Duration {
	d := backoff[min(attempt, len(backoff))-1]
	return d + time.Duration((rand.Float64()*0.2-0.1)*float64(d))
}

// outcome is what one attempt found.
type outcome struct {
	status   int
	err      string
	response string
	took     time.Duration
	gone     bool // 410: the receiver asked never to be called again
}

func (o outcome) ok() bool { return o.err == "" && o.status >= 200 && o.status < 300 }

// attempt posts d to the hook once.
func attempt(ctx context.Context, client *http.Client, hook config.Webhook, key []byte, d store.Delivery, now time.Time) outcome {
	ctx, cancel := context.WithTimeout(ctx, hook.Timeout.Std())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook.URL, bytes.NewReader(d.Payload))
	if err != nil {
		return outcome{err: ops.Scrub(err.Error())}
	}
	for k, v := range hook.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PromptGate-Webhooks/"+version.Version)
	signHeaders(req.Header, key, d.EventID, now, d.Payload)
	start := time.Now()
	res, err := client.Do(req)
	o := outcome{took: time.Since(start)}
	if err != nil {
		inner := err
		if u := errors.Unwrap(err); u != nil { // drop url.Error's "Post <url>:"
			inner = u
		}
		o.err = ops.Scrub(inner.Error())
		switch {
		case netguard.IsBlocked(err):
			o.err += " — a receiver on an internal address needs private: true or security.ssrf.allow"
		case errors.Is(err, context.DeadlineExceeded):
			o.err = "no answer within " + hook.Timeout.String()
		}
		return o
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, keepResponse))
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20)) // let the connection be reused
	o.status, o.response, o.gone = res.StatusCode, printable(body), res.StatusCode == http.StatusGone
	if !o.ok() {
		o.err = "answered " + res.Status
		if loc := res.Header.Get("Location"); res.StatusCode/100 == 3 && loc != "" {
			o.err += " (redirects are not followed)"
		}
	}
	return o
}

// printable keeps a receiver's answer safe to show: valid UTF-8 with
// control characters other than newline and tab dropped.
func printable(b []byte) string {
	s := strings.ToValidUTF8(string(b), "�")
	return strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// settle turns an attempt into the delivery's next state.
func settle(d store.Delivery, o outcome, now time.Time) store.Delivery {
	d.Attempts++
	d.LastStatus, d.LastError, d.Response, d.Duration = o.status, o.err, o.response, o.took
	switch {
	case o.ok():
		d.State, d.DoneAt = store.DeliveryDelivered, now
	case o.gone || d.Attempts >= MaxAttempts:
		d.State, d.DoneAt = store.DeliveryFailed, now
	default:
		d.NextAt = now.Add(retryAfter(d.Attempts))
	}
	return d
}
