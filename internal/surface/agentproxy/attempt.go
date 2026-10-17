// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/proxy"
	"github.com/promptgate-ai/promptgate/internal/usage"
)

// forward tries the admitted candidates in order. It moves on only while
// nothing has been written to the client: when a provider is at its rate
// limit, or fails in a way the alias's fallback_on names. The last
// candidate's answer always goes to the client as it is.
func (h *Handler) forward(x *exchange) {
	var (
		skipped   *rejection // first local refusal (provider rate limit)
		failures  []string   // what went wrong before the answer, for the log
		contacted bool       // some provider was called
	)
	for i, c := range x.cands {
		last := i == len(x.cands)-1
		if rej := h.takeProvider(x, c); rej != nil {
			skipped = cmpRejection(skipped, rej)
			failures = append(failures, c.provider.Name+" rate-limited")
			continue
		}
		body, err := x.bodyFor(c)
		if err != nil {
			h.reject(x, reject(http.StatusBadRequest, "request body is not valid JSON: "+err.Error()))
			return
		}
		x.sel = c
		x.ev.Provider, x.ev.Preset, x.ev.Model = c.provider.Name, c.provider.Preset, c.model
		var retry func(int) bool
		if !last && x.alias != nil {
			retry = x.alias.Trigger.Status
		}
		offset := time.Since(x.start)
		contacted = true
		res, err := h.fwd.Forward(x.w, x.r, proxy.Target{
			Provider: c.provider, Path: x.rt.upstream, RawQuery: x.r.URL.RawQuery, Body: body,
			APIKey: c.apiKey, Auth: authScheme(x.rt.family, c.provider), Retry: retry,
			OnResponse: func(hdr http.Header) io.Writer {
				x.ev.Tap = usage.NewTap(hdr.Get("Content-Type"))
				return x.ev.Tap
			},
		})
		x.ev.Fallback = strings.Join(failures, ", ")
		switch {
		case errors.Is(err, proxy.ErrRetryable):
			failures = append(failures, c.provider.Name+" "+strconv.Itoa(res.Status))
			continue
		case res.Status != 0:
			x.ev.Status, x.ev.Bytes, x.ev.Err = res.Status, res.Bytes, err
			x.ev.TTFB, x.ev.Duration = offset+res.TTFB, offset+res.Duration
			h.observe(x.ev)
			return
		case x.r.Context().Err() != nil:
			// The client went away first: nothing to answer, and not the
			// provider's fault. 499 follows the nginx convention.
			x.ev.Status, x.ev.Err, x.ev.Duration = StatusClientClosed, errors.New("client closed request"), time.Since(x.start)
			h.observe(x.ev)
			return
		case !last && x.alias != nil && x.alias.Trigger.Unreachable:
			failures = append(failures, c.provider.Name+" unreachable")
			continue
		}
		h.reject(x, reject(http.StatusBadGateway, "provider "+c.provider.Name+" is unreachable"+x.unusableNote()))
		return
	}
	x.ev.Fallback = strings.Join(failures, ", ")
	if !contacted { // every candidate was at its rate limit
		h.refund(x)
		h.reject(x, skipped)
		return
	}
	rej := reject(http.StatusServiceUnavailable, "no provider could serve the request: "+x.ev.Fallback+x.unusableNote())
	if skipped != nil {
		rej.header = skipped.header // Retry-After of the rate limit
	}
	h.reject(x, rej)
}

// bodyFor rewrites the request for one candidate. The received body is
// never modified, so every candidate starts from the client's request.
func (x *exchange) bodyFor(c selection) ([]byte, error) {
	if !c.rewrite || len(x.body) == 0 {
		return x.body, nil
	}
	return applySelection(x.body, x.fields[0], c, x.rt.system)
}

// unusableNote explains fallbacks that were never tried.
func (x *exchange) unusableNote() string {
	if len(x.unusable) == 0 {
		return ""
	}
	return " (fallbacks not usable: " + strings.Join(x.unusable, "; ") + ")"
}

// cmpRejection keeps the first rejection.
func cmpRejection(first, next *rejection) *rejection {
	if first != nil {
		return first
	}
	return next
}
