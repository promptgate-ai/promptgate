// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/llm/sse"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// reply is what one POST brought back.
type reply struct {
	status int
	msg    *mcp.Message // nil for 202 and for bodies that aren't JSON-RPC
	header http.Header
}

// headers sets what every request to the server carries.
func (c *HTTP) headers(h http.Header, s *session) {
	for k, v := range c.o.Headers {
		h[k] = append([]string(nil), v...)
	}
	if s.info.Era == mcp.EraLegacy {
		if s.info.Version != "" {
			h.Set(mcp.HeaderProtocolVersion, s.info.Version)
		}
		if s.id != "" {
			h.Set(mcp.HeaderSessionID, s.id)
		}
	}
}

// send POSTs one message and reads the answer: a JSON body or an SSE
// stream of notifications that ends with the response.
func (c *HTTP) send(ctx context.Context, s *session, msg *mcp.Message, extra http.Header, notify func(*mcp.Message)) (reply, error) {
	body, err := msg.Encode()
	if err != nil {
		return reply{}, err
	}
	post := func(auth string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.o.URL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		h := req.Header
		c.headers(h, s)
		for k, v := range extra {
			h[k] = v
		}
		h.Set("Content-Type", "application/json")
		h.Set("Accept", "application/json, text/event-stream")
		if s.info.Era == mcp.EraModern {
			mcp.SetHeaders(h, msg, s.info.Version)
		}
		if auth != "" {
			h.Set("Authorization", auth)
		}
		res, err := c.o.Client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("mcp server unreachable: %w", err)
		}
		return res, nil
	}
	// Without a token (not connected yet) the request goes out bare:
	// many servers answer some requests without one, and a 401 then
	// says what is missing.
	var auth string
	var authErr error
	if c.o.Auth != nil {
		auth, authErr = c.o.Auth.Authorization(ctx)
	}
	res, err := post(auth)
	if err != nil {
		return reply{}, err
	}
	if res.StatusCode == http.StatusUnauthorized && authErr != nil {
		res.Body.Close()
		return reply{status: res.StatusCode}, fmt.Errorf("%w: %v", ErrUnauthorized, authErr)
	}
	if res.StatusCode == http.StatusUnauthorized && c.o.Auth != nil && auth != "" {
		// The token was revoked or expired early: renew it once.
		c.o.Auth.Rejected(auth)
		if renewed, aerr := c.o.Auth.Authorization(ctx); aerr == nil && renewed != auth {
			res.Body.Close()
			if res, err = post(renewed); err != nil {
				return reply{}, err
			}
		}
	}
	defer res.Body.Close()
	r := reply{status: res.StatusCode, header: res.Header}
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return r, fmt.Errorf("%w (HTTP %d)", ErrUnauthorized, res.StatusCode)
	case res.StatusCode == http.StatusAccepted:
		return r, nil
	}
	ct, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if ct == "text/event-stream" {
		r.msg, err = c.readStream(res.Body, s, msg.ID, notify)
		return r, err
	}
	r.msg, err = c.readJSON(res.Body, res.StatusCode)
	return r, err
}

// readJSON reads a single-message body. Error statuses may come without
// a JSON-RPC body; that is no protocol error, just no message.
func (c *HTTP) readJSON(body io.Reader, status int) (*mcp.Message, error) {
	b, err := io.ReadAll(io.LimitReader(body, c.o.MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("mcp server: %w", err)
	}
	if int64(len(b)) > c.o.MaxBytes {
		return nil, ErrTooLarge
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	m, e := mcp.Decode(b)
	if e != nil {
		if status >= 200 && status < 300 {
			return nil, fmt.Errorf("%w: %s", ErrProtocol, e.Message)
		}
		return nil, nil
	}
	return m, nil
}

// readStream reads SSE events until the response to id arrives. Each
// message is bounded by MaxBytes, the stream as a whole is not: a long
// tool call may report progress for minutes.
func (c *HTTP) readStream(body io.Reader, s *session, id jsontext.Value, notify func(*mcp.Message)) (*mcp.Message, error) {
	want, _ := mcp.IDKey(id)
	var (
		p       sse.Parser
		pending int64 // bytes since the last complete event
		found   *mcp.Message
		buf     = make([]byte, 32<<10)
	)
	handle := func(ev sse.Event) error {
		pending = 0
		if len(bytes.TrimSpace(ev.Data)) == 0 {
			return nil
		}
		m, e := mcp.Decode(ev.Data)
		if e != nil {
			return fmt.Errorf("%w: %s", ErrProtocol, e.Message)
		}
		switch m.Kind() {
		case mcp.KindResult, mcp.KindError:
			if got, _ := mcp.IDKey(m.ID); got == want || m.ID == nil {
				found = m
				return io.EOF
			}
		case mcp.KindNotification:
			if notify != nil {
				notify(m)
			}
		case mcp.KindRequest:
			go c.answer(s, m)
		}
		return nil
	}
	for {
		n, rerr := body.Read(buf)
		if pending += int64(n); pending > c.o.MaxBytes {
			return nil, ErrTooLarge
		}
		if err := p.Feed(buf[:n], handle); err != nil {
			if found != nil {
				return found, nil
			}
			return nil, err
		}
		if rerr == io.EOF {
			if err := p.Flush(handle); err == io.EOF && found != nil {
				return found, nil
			}
			return nil, fmt.Errorf("%w: %v", ErrProtocol, errNoResponse)
		}
		if rerr != nil {
			return nil, fmt.Errorf("mcp server: %w", rerr)
		}
	}
}

// answer replies to a request a legacy server sent on a stream. PromptGate
// declares no client capabilities, so only ping gets a real answer.
func (c *HTTP) answer(s *session, req *mcp.Message) {
	var resp *mcp.Message
	if req.Method == mcp.MethodPing {
		resp, _ = mcp.NewResult(req.ID, nil)
	} else {
		resp = mcp.NewError(req.ID, mcp.Errorf(mcp.CodeMethodNotFound, "PromptGate does not forward %s", req.Method))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _ = c.send(ctx, s, resp, nil, nil)
}

// cancelLegacy tells a legacy server PromptGate gave up on a request.
func (c *HTTP) cancelLegacy(s *session, id jsontext.Value) {
	n, err := mcp.NewNotification(mcp.MethodCancelled, map[string]any{"requestId": id, "reason": "cancelled by PromptGate"})
	if err != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = c.send(ctx, s, n, nil, nil)
	}()
}
