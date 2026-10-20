// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package pipeline

import (
	"time"

	"github.com/promptgate-ai/promptgate/internal/cache"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/guard/restore"
)

// CacheHeader says whether an endpoint answer came from the cache:
// "hit" or "miss".
const CacheHeader = "X-PromptGate-Cache"

// cacheKey names the answer to this exact request: the endpoint version,
// the scope that may share it, the format, the upstream the first
// candidate goes to, and the request as the provider would get it —
// after guardrails, so masked values are part of the key, never the
// originals. Without a pg_ key the caller's provider key is part of it:
// callers never share answers across credentials.
func (x *exchange) cacheKey(scope string) string {
	ep, c := x.ep, x.cands[0]
	who := ""
	switch scope {
	case config.CacheScopeEndpoint:
	case config.CacheScopeUser:
		who = x.ev.Key + "\x00" + x.user.ID
	default:
		who = x.ev.Key
	}
	if x.dec.Managed == nil {
		who += "\x00" + x.dec.PassKey
	}
	return cache.Key([]byte(ep.Slug), []byte(ep.Version), []byte(who), []byte(x.rt.family.format()),
		[]byte(c.provider.Name), []byte(c.model), x.body)
}

// serveCached answers from the cache. Redacted values in the stored
// answer are restored from this request's guardrails, never another's.
func (h *Engine) serveCached(x *exchange, e *cache.Entry) {
	w := restore.NewWriter(x.w, x.vault)
	w.Header().Set("Content-Type", e.ContentType)
	w.Header().Set(CacheHeader, "hit")
	w.WriteHeader(e.Status)
	n, err := w.Write(e.Body)
	if rw, ok := w.(*restore.Writer); ok {
		_ = rw.Close()
	}
	x.ev.Status, x.ev.Bytes, x.ev.Err, x.ev.Ext().CacheHit = e.Status, int64(n), err, true
	x.ev.Provider, x.ev.Model = e.Provider, e.Model
	x.ev.Duration = time.Since(x.start)
	x.ev.TTFB = x.ev.Duration
	h.observe(x.ev)
}

// lookupCache serves a cached answer, or arms the cache for this one.
// It reports whether the request is answered.
func (h *Engine) lookupCache(x *exchange) bool {
	cfg := x.ep.Config.Cache
	key := x.cacheKey(cfg.Scope)
	if e, ok := h.cache.Get(key, time.Now()); ok {
		h.serveCached(x, e)
		return true
	}
	x.cached = key
	x.w.Header().Set(CacheHeader, "miss")
	return false
}

// storeCache keeps a successful answer as the provider sent it.
func (h *Engine) storeCache(x *exchange) {
	t := x.tee
	if x.cached == "" || t == nil || t.status < 200 || t.status > 299 || t.over {
		return
	}
	h.cache.Put(x.cached, cache.Entry{Status: t.status, ContentType: t.Header().Get("Content-Type"),
		Body: append([]byte(nil), t.buf.Bytes()...), Provider: x.ev.Provider, Model: x.ev.Model},
		x.ep.Config.Cache.TTL.Std(), time.Now())
}
