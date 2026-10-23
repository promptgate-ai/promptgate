// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/netguard"
)

// clients holds one long-lived client per origin and SSRF setting, so
// keep-alive connections are reused across requests and reloads; a
// changed allowlist gets fresh connections.
type clients struct {
	mu sync.Mutex
	m  map[string]*http.Client
}

func newClients() *clients { return &clients{m: map[string]*http.Client{}} }

// get returns the client for an API's target.
func (cs *clients) get(api config.API, ssrf config.SSRF, target *url.URL) *http.Client {
	id := target.Scheme + "://" + target.Host + "|"
	if api.Private {
		id += "private"
	} else {
		id += strings.Join(ssrf.Allow, ",")
	}
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if c, ok := cs.m[id]; ok {
		return c
	}
	c := &http.Client{
		Transport: newTransport(ssrf.Guard(api.Private)),
		// A redirect goes back to the caller as it is: following it would
		// carry the API's credentials to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	cs.m[id] = c
	return c
}

// close drops idle connections.
func (cs *clients) close() {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, c := range cs.m {
		c.CloseIdleConnections()
	}
}

// newTransport dials through the SSRF guard. A proxy from the
// environment is dialled unchecked — it is the operator's — and the
// target's addresses are checked before the request instead.
func newTransport(g *netguard.Guard) *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	dial := g.DialContext(dialer)
	proxies := proxyAddrs()
	return &http.Transport{
		Proxy: func(r *http.Request) (*url.URL, error) {
			u, err := http.ProxyFromEnvironment(r)
			if u != nil && err == nil {
				err = g.CheckHost(r.Context(), nil, r.URL.Hostname())
			}
			return u, err
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if proxies[addr] {
				return dialer.DialContext(ctx, network, addr)
			}
			return dial(ctx, network, addr)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          512,
		MaxIdleConnsPerHost:   128,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
		DisableCompression:    true, // bytes pass through as the API sent them
		WriteBufferSize:       32 << 10,
		ReadBufferSize:        32 << 10,
	}
}

// proxyAddrs are the host:port of the proxies the environment names.
func proxyAddrs() map[string]bool {
	out := map[string]bool{}
	for _, v := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		s := os.Getenv(v)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "://") {
			s = "http://" + s
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			continue
		}
		port := u.Port()
		if port == "" {
			port = map[string]string{"https": "443", "socks5": "1080"}[u.Scheme]
			if port == "" {
				port = "80"
			}
		}
		out[net.JoinHostPort(u.Hostname(), port)] = true
	}
	return out
}
