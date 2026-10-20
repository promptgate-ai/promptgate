// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// localGateway is a private gateway inside the CLI process, with the current
// config and one extra pg_ key of its own: replay and eval run requests
// through the full pipeline without a running service.
type localGateway struct {
	base, key string
	stop      func()
	events    chan event.Event // one per request; calls are sequential
}

// cliKey names the temporary key the in-process gateway accepts.
const cliKey = "promptgate-cli"

// startGateway starts it. providerKey, when set, is sent instead of the
// temporary pg_ key: a passthrough credential for configs without
// server-side provider keys.
func (a *App) startGateway(cfg *config.Config, providerKey string) (*localGateway, error) {
	plain, hash, err := auth.Generate()
	if err != nil {
		return nil, err
	}
	if providerKey != "" {
		plain = providerKey
	}
	c := *cfg
	c.Keys = append(append([]config.Key(nil), cfg.Keys...), config.Key{Name: cliKey, Hash: hash})
	c.Logging.Bodies = false
	snap, err := snapshot.Build(&c, a.Catalog, a.Getenv)
	if err != nil {
		return nil, err
	}
	g := &localGateway{key: plain, events: make(chan event.Event, 16)}
	srv := server.New(snap, slog.New(slog.DiscardHandler), func(e event.Event) {
		select {
		case g.events <- e:
		default:
		}
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = srv.Serve(ctx, ln); close(done) }()
	g.base, g.stop = "http://"+ln.Addr().String(), func() { cancel(); <-done }
	return g, nil
}

// call is one request through the in-process gateway.
type call struct {
	Status  int           `json:"status"`
	Body    string        `json:"-"`
	Answer  string        `json:"answer"`
	Latency time.Duration `json:"-"`
	Input   int64         `json:"input_tokens"`
	Output  int64         `json:"output_tokens"`
	Event   event.Event   `json:"-"`
}

func (g *localGateway) post(path string, body []byte) (call, error) {
	req, err := http.NewRequest(http.MethodPost, g.base+path, strings.NewReader(string(body)))
	if err != nil {
		return call{}, err
	}
	req.Header.Set("Authorization", "Bearer "+g.key)
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return call{}, err
	}
	b, err := io.ReadAll(res.Body)
	res.Body.Close()
	c := call{Status: res.StatusCode, Body: string(b), Latency: time.Since(start), Answer: answerText(b)}
	select { // the event may follow the response by a moment
	case c.Event = <-g.events:
	case <-time.After(5 * time.Second):
	}
	u := c.Event.Usage()
	c.Input, c.Output = u.Input+u.CacheRead+u.CacheWrite, u.Output
	return c, err
}

// answerText reads the answer of an OpenAI or Anthropic response, or an
// error message.
func answerText(body []byte) string {
	var r struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Type, Text string
		} `json:"content"`
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &r) != nil {
		return ""
	}
	if len(r.Choices) > 0 {
		return r.Choices[0].Message.Content
	}
	var b strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" {
			b.WriteString(c.Text)
		}
	}
	if b.Len() == 0 && r.Error != nil {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(r.Error, &e)
		return e.Message
	}
	return b.String()
}
