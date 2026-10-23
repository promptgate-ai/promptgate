// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// Defaults for HTTPOptions.
const (
	DefaultTimeout  = 60 * time.Second
	DefaultMaxBytes = 4 << 20
)

// HTTPOptions configure a Streamable HTTP server.
type HTTPOptions struct {
	URL string
	// Headers go with every request, e.g. Authorization. They carry
	// secrets and are never logged.
	Headers http.Header
	// Timeout bounds one call, connecting included; 0 = DefaultTimeout.
	Timeout time.Duration
	// MaxBytes bounds one message from the server; 0 = DefaultMaxBytes.
	MaxBytes int64
	// Client is the pooled HTTP client; nil = one that never follows
	// redirects (credentials must not travel to another host).
	Client *http.Client
	// Auth supplies an OAuth Authorization header per request; nil for
	// none (or a static one in Headers). Without a token a request goes
	// out bare, and a 401 reports why there is none.
	Auth Authorizer
}

// Authorizer supplies the Authorization header of an OAuth connection:
// a current token, renewed once when the server rejects it.
type Authorizer interface {
	Authorization(ctx context.Context) (string, error)
	// Rejected reports a value the server answered 401 to.
	Rejected(value string)
}

// HTTP is a Streamable HTTP connection to one server, either era.
type HTTP struct {
	o    HTTPOptions
	ids  atomic.Int64
	mu   sync.Mutex
	sess *session      // nil until connected
	wait chan struct{} // closed when an in-flight connect ends
	err  error         // the last failed connect
}

// State reports the session, if any, and the last failure.
func (c *HTTP) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := State{Connected: c.sess != nil}
	if c.sess != nil {
		st.Info = c.sess.info
	}
	if c.err != nil {
		st.Err = c.err.Error()
	}
	return st
}

// session is one era decision: the probe result, and for legacy
// servers the initialize handshake and its session id.
type session struct {
	info Info
	id   string // Mcp-Session-Id, legacy only, may be empty
}

// NewHTTP returns a connection; nothing is sent until the first call.
func NewHTTP(o HTTPOptions) *HTTP {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = DefaultMaxBytes
	}
	if o.Client == nil {
		o.Client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	return &HTTP{o: o}
}

// Info connects if needed and describes the server.
func (c *HTTP) Info(ctx context.Context) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	s, err := c.session(ctx)
	if err != nil {
		return Info{}, err
	}
	return s.info, nil
}

// Call sends one request in the server's era. A legacy session the
// server has forgotten (404) or a modern server that changed versions is
// set up again once.
func (c *HTTP) Call(ctx context.Context, method string, params jsontext.Value, o CallOptions) (*mcp.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, c.o.Timeout)
	defer cancel()
	for attempt := 0; ; attempt++ {
		s, err := c.session(ctx)
		if err != nil {
			return nil, err
		}
		p, err := outbound(params, s.info)
		if err != nil {
			return nil, err
		}
		msg := &mcp.Message{JSONRPC: "2.0", ID: mcp.IntID(c.ids.Add(1)), Method: method, Params: p}
		r, err := c.send(ctx, s, msg, o.Headers, o.Notify)
		if err != nil {
			if ctx.Err() != nil && s.info.Era == mcp.EraLegacy {
				c.cancelLegacy(s, msg.ID) // legacy servers don't treat a closed stream as cancel
			}
			return nil, err
		}
		if attempt == 0 && stale(s, r) {
			c.reset(s)
			continue
		}
		if r.msg == nil || r.msg.Kind() != mcp.KindResult && r.msg.Kind() != mcp.KindError {
			return nil, fmt.Errorf("%w: HTTP %d without a JSON-RPC response", ErrProtocol, r.status)
		}
		return r.msg, nil
	}
}

// stale reports a session that must be set up again.
func stale(s *session, r reply) bool {
	if s.info.Era == mcp.EraLegacy {
		return s.id != "" && r.status == http.StatusNotFound
	}
	return r.msg != nil && r.msg.Kind() == mcp.KindError && r.msg.Error.Code == mcp.CodeUnsupportedProtocolVersion
}

// session returns the current session, connecting once for all callers.
func (c *HTTP) session(ctx context.Context) (*session, error) {
	for {
		c.mu.Lock()
		if s := c.sess; s != nil {
			c.mu.Unlock()
			return s, nil
		}
		if w := c.wait; w != nil {
			c.mu.Unlock()
			select {
			case <-w:
				continue // connected, or failed and we try ourselves
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		w := make(chan struct{})
		c.wait = w
		c.mu.Unlock()
		s, err := c.connect(ctx)
		c.mu.Lock()
		c.wait = nil
		if err == nil {
			c.sess = s
		}
		c.err = err
		c.mu.Unlock()
		close(w)
		return s, err
	}
}

func (c *HTTP) reset(s *session) {
	c.mu.Lock()
	if c.sess == s {
		c.sess = nil
	}
	c.mu.Unlock()
}

// connect probes with server/discover and falls back to initialize for
// legacy servers, following the spec's detection rules.
func (c *HTTP) connect(ctx context.Context) (*session, error) {
	probe := &session{info: Info{Era: mcp.EraModern, Version: mcp.LatestModern}}
	params, err := outbound(nil, probe.info)
	if err != nil {
		return nil, err
	}
	msg := &mcp.Message{JSONRPC: "2.0", ID: mcp.IntID(c.ids.Add(1)), Method: mcp.MethodDiscover, Params: params}
	r, err := c.send(ctx, probe, msg, nil, nil)
	if err != nil {
		return nil, err
	}
	p := mcp.ProbeHTTP(r.status, r.msg)
	switch {
	case p.Era == mcp.EraUnknown:
		return nil, fmt.Errorf("mcp server answered HTTP %d", r.status)
	case p.Era == mcp.EraLegacy:
		return c.initialize(ctx)
	case p.Version == "":
		return nil, fmt.Errorf("%w: it offers %v", ErrNoVersion, p.Supported)
	}
	info := Info{Era: mcp.EraModern, Version: p.Version}
	if r.msg.Kind() == mcp.KindResult {
		var d mcp.DiscoverResult
		if json.Unmarshal(r.msg.Result, &d) == nil {
			info.Capabilities, info.Instructions = d.Capabilities, d.Instructions
			info.Server = serverInfo(d.Meta)
		}
	}
	return &session{info: info}, nil
}

// initialize opens a legacy session.
func (c *HTTP) initialize(ctx context.Context) (*session, error) {
	init := &session{info: Info{Era: mcp.EraLegacy}}
	params := mcp.InitializeParams{ProtocolVersion: mcp.LatestLegacy, Capabilities: noCapabilities, ClientInfo: Client}
	msg, err := mcp.NewRequest(mcp.IntID(c.ids.Add(1)), mcp.MethodInitialize, params)
	if err != nil {
		return nil, err
	}
	r, err := c.send(ctx, init, msg, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.msg == nil || r.msg.Kind() != mcp.KindResult {
		return nil, fmt.Errorf("%w: initialize failed with HTTP %d%s", ErrProtocol, r.status, errText(r.msg))
	}
	var res mcp.InitializeResult
	if err := json.Unmarshal(r.msg.Result, &res); err != nil {
		return nil, fmt.Errorf("%w: initialize result: %v", ErrProtocol, err)
	}
	if !mcp.Supported(res.ProtocolVersion) || mcp.IsModern(res.ProtocolVersion) {
		return nil, fmt.Errorf("%w: it answered initialize with %q", ErrNoVersion, res.ProtocolVersion)
	}
	s := &session{id: r.header.Get(mcp.HeaderSessionID), info: Info{
		Era: mcp.EraLegacy, Version: res.ProtocolVersion, Server: res.ServerInfo,
		Capabilities: res.Capabilities, Instructions: res.Instructions,
	}}
	done, _ := mcp.NewNotification(mcp.MethodInitialized, nil)
	if _, err := c.send(ctx, s, done, nil, nil); err != nil {
		return nil, err
	}
	return s, nil
}

func serverInfo(meta jsontext.Value) mcp.Implementation {
	var info mcp.Implementation
	var all map[string]jsontext.Value
	if json.Unmarshal(meta, &all) == nil && all[mcp.MetaServerInfo] != nil {
		_ = json.Unmarshal(all[mcp.MetaServerInfo], &info)
	}
	return info
}

func errText(m *mcp.Message) string {
	if m != nil && m.Error != nil {
		return ": " + m.Error.Message
	}
	return ""
}

// Close ends a legacy session with DELETE, as the legacy transport asks.
func (c *HTTP) Close() error {
	c.mu.Lock()
	s := c.sess
	c.sess = nil
	c.mu.Unlock()
	if s == nil || s.id == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.o.URL, nil)
	if err != nil {
		return err
	}
	c.headers(req.Header, s)
	res, err := c.o.Client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

var errNoResponse = errors.New("stream ended without a response")
