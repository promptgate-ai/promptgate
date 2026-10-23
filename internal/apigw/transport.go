// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"net/http"
	"net/url"
	"strings"
	"sync"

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
		Transport: netguard.Transport(ssrf.Guard(api.Private)),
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
