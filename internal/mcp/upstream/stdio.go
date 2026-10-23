// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// ErrClosed: the connection was closed (config reload, shutdown).
var ErrClosed = errors.New("mcp server connection closed")

// Restart pacing for servers that keep crashing.
const (
	restartFirst  = time.Second
	restartMax    = time.Minute
	stableUptime  = 30 * time.Second // a run this long resets the backoff
	defaultProbe  = 30 * time.Second
	stdioMaxLines = DefaultMaxBytes
)

// StdioOptions configure a server PromptGate starts as a child process.
type StdioOptions struct {
	Name    string // for the log
	Command string
	Args    []string
	// Env is the server's own environment; only basics such as PATH and
	// HOME are inherited from PromptGate.
	Env map[string]string
	Dir string
	// Timeout bounds one call, a start included; 0 = DefaultTimeout.
	Timeout time.Duration
	// MaxBytes bounds one message line; 0 = DefaultMaxBytes.
	MaxBytes int64
	// IdleStop stops a server unused this long; 0 = never.
	IdleStop time.Duration
	// ProbeTimeout is how long a silent server has before it counts as
	// legacy; 0 = 30s (a first npx start downloads the package).
	ProbeTimeout time.Duration
	Log          *slog.Logger
	// Health hears when the program fails to start or crashes (up
	// false) and when it runs again after that; may be nil. It must
	// not block.
	Health func(up bool, err error)
}

// Stdio is a server run as a child process, started on first use and
// restarted after a crash with backoff. The era found by the first
// probe holds for restarts of the same configuration.
type Stdio struct {
	o             StdioOptions
	ids           atomic.Int64
	stderr, noise limiter

	mu      sync.Mutex
	p       *proc
	wait    chan struct{} // closed when an in-flight start ends
	era     mcp.Era
	fails   int
	retryAt time.Time
	lastErr error
	active  int
	idle    *time.Timer
	closed  bool
	stopped map[*proc]bool // stopped on purpose, not crashed
	down    bool           // Health was told the program is down
}

// State reports whether the program runs, and its last failure.
func (s *Stdio) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := State{Connected: s.p != nil && !s.closed}
	if st.Connected {
		st.Info = s.p.info
	}
	if s.lastErr != nil {
		st.Err = s.lastErr.Error()
	}
	return st
}

// NewStdio returns a connection; the process starts on the first call.
func NewStdio(o StdioOptions) *Stdio {
	if o.Timeout <= 0 {
		o.Timeout = DefaultTimeout
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = stdioMaxLines
	}
	if o.ProbeTimeout <= 0 {
		o.ProbeTimeout = defaultProbe
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Stdio{o: o, stopped: map[*proc]bool{}}
}

// Info starts the server if needed and describes it.
func (s *Stdio) Info(ctx context.Context) (Info, error) {
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()
	p, release, err := s.acquire(ctx)
	if err != nil {
		return Info{}, err
	}
	release()
	return p.info, nil
}

// Call sends one request. A client's progress token is swapped for one
// of PromptGate's, so clients sharing the process never see each
// other's progress.
func (s *Stdio) Call(ctx context.Context, method string, params jsontext.Value, o CallOptions) (*mcp.Message, error) {
	ctx, cancel := context.WithTimeout(ctx, s.o.Timeout)
	defer cancel()
	p, release, err := s.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if params, err = outbound(params, p.info); err != nil {
		return nil, err
	}
	id := s.ids.Add(1)
	var r *route
	var ours jsontext.Value
	if rm, e := mcp.ReadMeta(params); e == nil && rm.ProgressToken != nil {
		ours = jsontext.Value(strconv.Quote("pg-" + strconv.FormatInt(id, 10)))
		if params, e = mcp.EditMeta(params, map[string]jsontext.Value{mcp.MetaProgressToken: ours}); e != nil {
			return nil, e
		}
		r = &route{token: rm.ProgressToken, notify: o.Notify}
	}
	msg := &mcp.Message{JSONRPC: "2.0", ID: mcp.IntID(id), Method: method, Params: params}
	return p.request(ctx, msg, r, ours, true)
}

// acquire returns the running process, starting it once for all callers,
// and holds it busy until release.
func (s *Stdio) acquire(ctx context.Context) (*proc, func(), error) {
	for {
		s.mu.Lock()
		switch {
		case s.closed:
			s.mu.Unlock()
			return nil, nil, ErrClosed
		case s.p != nil:
			p := s.p
			s.busyLocked(1)
			s.mu.Unlock()
			return p, func() { s.busy(-1) }, nil
		case s.wait != nil:
			w := s.wait
			s.mu.Unlock()
			select {
			case <-w:
				continue
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			}
		case time.Now().Before(s.retryAt):
			err := fmt.Errorf("mcp server %s failed, next start in %s: %w", s.o.Name,
				time.Until(s.retryAt).Round(time.Second), s.lastErr)
			s.mu.Unlock()
			return nil, nil, err
		}
		w := make(chan struct{})
		s.wait = w
		s.mu.Unlock()
		p, err := s.start(ctx)
		s.mu.Lock()
		s.wait = nil
		switch {
		case err != nil:
			s.failedLocked(err, 0)
		case s.closed:
			s.stopped[p] = true
			go p.stop()
			err = ErrClosed
		default:
			s.p = p
			s.healthLocked(true, nil)
		}
		s.mu.Unlock()
		close(w)
		if err != nil {
			return nil, nil, err
		}
	}
}

// start spawns the process and talks it into an era.
func (s *Stdio) start(ctx context.Context) (*proc, error) {
	p, err := s.spawn()
	if err != nil {
		return nil, err
	}
	if err := s.handshake(ctx, p); err != nil {
		s.mu.Lock()
		s.stopped[p] = true
		s.mu.Unlock()
		go p.stop()
		return nil, err
	}
	s.o.Log.Info("mcp server started", "server", s.o.Name, "era", p.info.Era.String(), "version", p.info.Version)
	return p, nil
}

// handshake probes with server/discover — unless an earlier run showed
// a legacy server — and opens a legacy session when needed.
func (s *Stdio) handshake(ctx context.Context, p *proc) error {
	s.mu.Lock()
	era := s.era
	s.mu.Unlock()
	if era != mcp.EraLegacy {
		pctx, cancel := context.WithTimeout(ctx, s.o.ProbeTimeout)
		info := Info{Era: mcp.EraModern, Version: mcp.LatestModern}
		params, _ := outbound(nil, info)
		msg := &mcp.Message{JSONRPC: "2.0", ID: mcp.IntID(s.ids.Add(1)), Method: mcp.MethodDiscover, Params: params}
		resp, err := p.request(pctx, msg, nil, nil, false)
		cancel()
		if err != nil && (ctx.Err() != nil || !errors.Is(err, context.DeadlineExceeded)) {
			return err // exited, or the caller gave up — not silence
		}
		pr := mcp.ProbeResult(resp)
		if pr.Era == mcp.EraModern {
			if pr.Version == "" {
				return fmt.Errorf("%w: it offers %v", ErrNoVersion, pr.Supported)
			}
			p.info = Info{Era: mcp.EraModern, Version: pr.Version}
			var d mcp.DiscoverResult
			if resp.Kind() == mcp.KindResult && json.Unmarshal(resp.Result, &d) == nil {
				p.info.Capabilities, p.info.Instructions, p.info.Server = d.Capabilities, d.Instructions, serverInfo(d.Meta)
			}
			s.remember(mcp.EraModern)
			return nil
		}
	}
	return s.initialize(ctx, p)
}

func (s *Stdio) initialize(ctx context.Context, p *proc) error {
	params := mcp.InitializeParams{ProtocolVersion: mcp.LatestLegacy, Capabilities: noCapabilities, ClientInfo: Client}
	msg, _ := mcp.NewRequest(mcp.IntID(s.ids.Add(1)), mcp.MethodInitialize, params)
	resp, err := p.request(ctx, msg, nil, nil, false)
	if err != nil {
		return err
	}
	if resp.Kind() != mcp.KindResult {
		return fmt.Errorf("%w: initialize failed%s", ErrProtocol, errText(resp))
	}
	var res mcp.InitializeResult
	if err := json.Unmarshal(resp.Result, &res); err != nil {
		return fmt.Errorf("%w: initialize result: %v", ErrProtocol, err)
	}
	if !mcp.Supported(res.ProtocolVersion) || mcp.IsModern(res.ProtocolVersion) {
		return fmt.Errorf("%w: it answered initialize with %q", ErrNoVersion, res.ProtocolVersion)
	}
	p.info = Info{Era: mcp.EraLegacy, Version: res.ProtocolVersion, Server: res.ServerInfo,
		Capabilities: res.Capabilities, Instructions: res.Instructions}
	s.remember(mcp.EraLegacy)
	done, _ := mcp.NewNotification(mcp.MethodInitialized, nil)
	return p.write(done)
}

func (s *Stdio) remember(era mcp.Era) {
	s.mu.Lock()
	s.era = era
	s.mu.Unlock()
}
