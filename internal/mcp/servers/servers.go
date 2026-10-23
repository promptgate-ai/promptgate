// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package servers keeps the connections to the MCP servers configured
// under mcp.servers. A reload only touches what changed: an unchanged
// server keeps its connection — and a local program keeps running —
// while changed and removed ones are closed and new ones opened.
package servers

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/mcp/upstream"
	"github.com/promptgate-ai/promptgate/internal/ops"
)

// Clients hands out the pooled HTTP client for an origin.
type Clients interface {
	Client(origin string) *http.Client
}

// Server is one configured, enabled server.
type Server struct {
	Name   string
	Config config.MCPServer
	Conn   upstream.Conn
}

// Transport names how PromptGate reaches the server.
func (s Server) Transport() string {
	if s.Config.Stdio() {
		return "stdio"
	}
	return "http"
}

// Target is where the server is: its URL without credentials, or its
// command line.
func (s Server) Target() string {
	if s.Config.Stdio() {
		return strings.TrimSpace(s.Config.Command + " " + strings.Join(s.Config.Args, " "))
	}
	if u, err := url.Parse(s.Config.URL); err == nil {
		u.User = nil
		return u.String()
	}
	return s.Config.URL
}

// Set holds the live connections.
type Set struct {
	clients Clients
	log     *slog.Logger
	mu      sync.RWMutex
	servers map[string]*entry
	extras  Extras
	guarded map[string]*http.Client // SSRF-checked clients, per origin and allowlist
	events  *ops.Bus                // hears of servers going down and up; may be nil
}

type entry struct {
	cfg      config.MCPServer
	maxBytes int64
	conn     upstream.Conn
}

// New returns an empty set; Apply fills it.
func New(clients Clients, log *slog.Logger) *Set {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &Set{clients: clients, log: log, servers: map[string]*entry{}, guarded: map[string]*http.Client{}}
}

// SetEvents reports servers that go down and come back on b. Call it
// before Apply.
func (s *Set) SetEvents(b *ops.Bus) { s.events = b }

// Apply brings the set in line with cfg. Eager programs are started in
// the background; Apply itself never waits on a server.
func (s *Set) Apply(cfg config.MCP) {
	s.mu.Lock()
	var closing []upstream.Conn
	var starting []upstream.Conn
	for name, e := range s.servers {
		want, ok := cfg.Servers[name]
		if !ok || want.Disabled || !reflect.DeepEqual(want, e.cfg) || e.maxBytes != cfg.MaxResultBytes {
			closing = append(closing, e.conn)
			delete(s.servers, name)
		}
	}
	for name, sc := range cfg.Servers {
		if _, kept := s.servers[name]; kept || sc.Disabled {
			continue
		}
		conn := s.open(name, sc, cfg.MaxResultBytes)
		s.servers[name] = &entry{cfg: sc, maxBytes: cfg.MaxResultBytes, conn: conn}
		if sc.Start == config.MCPStartEager {
			starting = append(starting, conn)
		}
	}
	s.mu.Unlock()
	for _, c := range closing {
		go func() { _ = c.Close() }()
	}
	for _, c := range starting {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if _, err := c.Info(ctx); err != nil {
				s.log.Warn("mcp server did not start", "err", err)
			}
		}()
	}
}

func (s *Set) open(name string, sc config.MCPServer, maxBytes int64) upstream.Conn {
	if sc.Stdio() {
		return upstream.NewStdio(upstream.StdioOptions{Name: name, Command: sc.Command, Args: sc.Args, Env: sc.Env,
			Dir: sc.Dir, Timeout: sc.Timeout.Std(), MaxBytes: maxBytes, IdleStop: sc.IdleStop.Std(), Log: s.log,
			Health: s.events.ServerHealth(name)})
	}
	h := http.Header{}
	for k, v := range sc.Headers {
		h.Set(k, v)
	}
	origin := ""
	if u, err := url.Parse(sc.URL); err == nil {
		origin = u.Scheme + "://" + u.Host
	}
	client, auth := s.remote(name, sc, origin)
	return upstream.NewHTTP(upstream.HTTPOptions{URL: sc.URL, Headers: h, Timeout: sc.Timeout.Std(),
		MaxBytes: maxBytes, Client: client, Auth: auth, Health: s.events.ServerHealth(name)})
}

// Restart closes a server's connection — a local program stops — and
// opens a fresh one, which connects (or starts) on its next call; an
// eager program starts at once. false: no such server.
func (s *Set) Restart(name string) bool {
	s.mu.Lock()
	e, ok := s.servers[name]
	if !ok {
		s.mu.Unlock()
		return false
	}
	old := e.conn
	e.conn = s.open(name, e.cfg, e.maxBytes)
	conn, eager := e.conn, e.cfg.Start == config.MCPStartEager
	s.mu.Unlock()
	go func() { _ = old.Close() }()
	if eager {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if _, err := conn.Info(ctx); err != nil {
				s.log.Warn("mcp server did not start", "server", name, "err", err)
			}
		}()
	}
	return true
}

// Get returns one server.
func (s *Set) Get(name string) (Server, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.servers[name]
	if !ok {
		return Server{}, false
	}
	return Server{Name: name, Config: e.cfg, Conn: e.conn}, true
}

// All returns the servers sorted by name.
func (s *Set) All() []Server {
	s.mu.RLock()
	out := make([]Server, 0, len(s.servers))
	for name, e := range s.servers {
		out = append(out, Server{Name: name, Config: e.cfg, Conn: e.conn})
	}
	s.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Names lists the server names, sorted.
func (s *Set) Names() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.servers))
	for n := range s.servers {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// Close closes every connection and stops every program, waiting for them.
func (s *Set) Close() {
	s.mu.Lock()
	all := s.servers
	s.servers = map[string]*entry{}
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, e := range all {
		wg.Go(func() { _ = e.conn.Close() })
	}
	wg.Wait()
}
