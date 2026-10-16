// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Pool hands out one long-lived HTTP client per upstream origin, so
// keep-alive connections (and HTTP/2 sessions) are reused across requests
// and across config reloads.
type Pool struct {
	mu      sync.Mutex
	clients map[string]*http.Client
}

// NewPool returns an empty pool.
func NewPool() *Pool { return &Pool{clients: map[string]*http.Client{}} }

// Client returns the shared client for an origin ("scheme://host").
func (p *Pool) Client(origin string) *http.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.clients[origin]; ok {
		return c
	}
	c := &http.Client{
		Transport: newTransport(),
		// Never follow redirects: a provider redirect must reach the
		// client unchanged, and credentials must not leak to other hosts.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p.clients[origin] = c
	return c
}

// Close drops idle connections of every client.
func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.clients {
		c.CloseIdleConnections()
	}
}

// newTransport is tuned for a proxy: many idle connections per host,
// HTTP/2 when the upstream offers it, no transparent decompression
// (bytes pass through unchanged) and no proxy-from-environment surprises
// beyond the standard HTTPS_PROXY support.
func newTransport() *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          1024,
		MaxIdleConnsPerHost:   256,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true,
		WriteBufferSize:       32 << 10,
		ReadBufferSize:        32 << 10,
	}
}
