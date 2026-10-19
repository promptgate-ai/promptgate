// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package proxy

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

// maxCallBody caps the answer of a gateway-internal call.
const maxCallBody = 8 << 20

// Call sends a request of the gateway's own — a guardrail asking a
// model — to a provider with its server-side key, headers and timeout,
// over the shared connection pool. It returns the status and body.
func (f *Forwarder) Call(ctx context.Context, p *catalog.Provider, path, query string, body []byte) (int, []byte, error) {
	if p.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, p.Timeout)
		defer cancel()
	}
	u := p.BaseURL + path
	if query != "" {
		u += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range p.Headers {
		req.Header.Set(k, v)
	}
	setAuth(req.Header, p.Auth, p.APIKey)
	res, err := f.pool.Client(req.URL.Scheme + "://" + req.URL.Host).Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrUpstream, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxCallBody))
	return res.StatusCode, b, err
}
