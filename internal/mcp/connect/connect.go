// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package connect is the stdio shim for agents that only start MCP
// servers as local programs: it reads messages from stdin, sends each to
// the running gateway over Streamable HTTP with a pg_ key, and writes
// the answers — and the notifications streamed with them — to stdout.
package connect

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// Options configure the shim.
type Options struct {
	URL    string // the gateway's MCP endpoint
	Key    string // a pg_ key
	In     io.Reader
	Out    io.Writer
	Client *http.Client // nil: a client without overall timeout
	// MaxBytes bounds one message in either direction; default 16 MiB.
	MaxBytes int
}

type shim struct {
	o   Options
	out sync.Mutex

	mu      sync.Mutex
	session string // legacy session id from initialize
	version string // its protocol version
	init    []byte // the initialize request, to open a new session
}

// Run serves until stdin ends, then ends the session.
func Run(ctx context.Context, o Options) error {
	if o.Client == nil {
		o.Client = &http.Client{}
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 16 << 20
	}
	s := &shim{o: o}
	sc := bufio.NewScanner(o.In)
	sc.Buffer(make([]byte, 64<<10), o.MaxBytes)
	var wg sync.WaitGroup
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		body := append([]byte(nil), line...)
		m, e := mcp.Decode(body)
		if e != nil {
			s.write(mcp.NewError(nil, e))
			continue
		}
		if m.Kind() == mcp.KindRequest && m.Method == mcp.MethodInitialize {
			wg.Wait() // a new session starts after the old one's requests
			s.mu.Lock()
			s.init, s.session = body, ""
			s.mu.Unlock()
			s.forward(ctx, m, body, true)
			continue
		}
		wg.Go(func() { s.forward(ctx, m, body, true) })
	}
	wg.Wait()
	s.end()
	return sc.Err()
}

// forward sends one message and relays the answer. A legacy session the
// gateway forgot (it restarted) is opened again once.
func (s *shim) forward(ctx context.Context, m *mcp.Message, body []byte, retry bool) {
	res, err := s.post(ctx, m, body)
	if err != nil {
		s.fail(m, "PromptGate is not reachable at "+s.o.URL+": "+err.Error())
		return
	}
	defer res.Body.Close()
	s.mu.Lock()
	expired := res.StatusCode == http.StatusNotFound && s.session != "" && s.init != nil
	s.mu.Unlock()
	if expired && retry && m.Method != mcp.MethodInitialize {
		_, _ = io.Copy(io.Discard, res.Body)
		if s.reinit(ctx) {
			s.forward(ctx, m, body, false)
			return
		}
	}
	if m.Method == mcp.MethodInitialize {
		s.remember(res)
	}
	if m.Kind() != mcp.KindRequest {
		// Notifications and the agent's responses get no answer, also
		// not an error one: JSON-RPC has nowhere to send it.
		_, _ = io.Copy(io.Discard, res.Body)
		return
	}
	switch ct := res.Header.Get("Content-Type"); {
	case res.StatusCode == http.StatusAccepted:
	case strings.HasPrefix(ct, "text/event-stream"):
		s.stream(res.Body)
	default:
		b, err := io.ReadAll(io.LimitReader(res.Body, int64(s.o.MaxBytes)))
		if err != nil {
			s.fail(m, "reading the answer: "+err.Error())
			return
		}
		reply, e := mcp.Decode(b)
		if e != nil {
			s.fail(m, fmt.Sprintf("PromptGate answered %d: %s", res.StatusCode, strings.TrimSpace(string(b))))
			return
		}
		if reply.ID == nil && m.Kind() == mcp.KindRequest {
			reply.ID = m.ID // errors before the message was read (401) carry no id
		}
		if m.Method == mcp.MethodInitialize && reply.Kind() == mcp.KindResult {
			var r struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			if json.Unmarshal(reply.Result, &r) == nil {
				s.mu.Lock()
				s.version = r.ProtocolVersion
				s.mu.Unlock()
			}
		}
		s.write(reply)
	}
}

func (s *shim) post(ctx context.Context, m *mcp.Message, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.o.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	h := req.Header
	h.Set("Authorization", "Bearer "+s.o.Key)
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	if rm, _ := mcp.ReadMeta(m.Params); rm.ProtocolVersion != "" {
		mcp.SetHeaders(h, m, rm.ProtocolVersion) // a modern client: the headers mirror the body
	} else if m.Method != mcp.MethodInitialize {
		s.mu.Lock()
		if s.session != "" {
			h.Set(mcp.HeaderSessionID, s.session)
		}
		if s.version != "" {
			h.Set(mcp.HeaderProtocolVersion, s.version)
		}
		s.mu.Unlock()
	}
	return s.o.Client.Do(req)
}

// remember keeps the session an initialize opened.
func (s *shim) remember(res *http.Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.session = res.Header.Get(mcp.HeaderSessionID)
}

// reinit opens a new session with the agent's own initialize request;
// its answer isn't relayed — the agent has one already.
func (s *shim) reinit(ctx context.Context) bool {
	s.mu.Lock()
	body := s.init
	s.mu.Unlock()
	m, e := mcp.Decode(body)
	if e != nil {
		return false
	}
	res, err := s.post(ctx, m, body)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	if res.StatusCode != http.StatusOK || res.Header.Get(mcp.HeaderSessionID) == "" {
		return false
	}
	s.remember(res)
	return true
}

// stream relays every message of an SSE answer.
func (s *shim) stream(r io.Reader) {
	var p sse.Parser
	buf := make([]byte, 32<<10)
	emit := func(ev sse.Event) error {
		if m, e := mcp.Decode(ev.Data); e == nil {
			s.write(m)
		}
		return nil
	}
	for {
		n, err := r.Read(buf)
		_ = p.Feed(buf[:n], emit)
		if err != nil {
			_ = p.Flush(emit)
			return
		}
	}
}

// write sends one message to the agent, on one line.
func (s *shim) write(m *mcp.Message) {
	b, err := m.Encode()
	if err != nil {
		return
	}
	v := jsontext.Value(b)
	_ = v.Compact()
	s.out.Lock()
	defer s.out.Unlock()
	_, _ = s.o.Out.Write(append(v, '\n'))
}

// fail answers a request the gateway couldn't; notifications get none.
func (s *shim) fail(m *mcp.Message, msg string) {
	if m.Kind() == mcp.KindRequest {
		s.write(mcp.NewError(m.ID, mcp.Errorf(mcp.CodeInternalError, "%s", msg)))
	}
}

// end closes a legacy session.
func (s *shim) end() {
	s.mu.Lock()
	id := s.session
	s.mu.Unlock()
	if id == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.o.URL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+s.o.Key)
	req.Header.Set(mcp.HeaderSessionID, id)
	if res, err := s.o.Client.Do(req); err == nil {
		res.Body.Close()
	}
}
