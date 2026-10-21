// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newLogger(w *syncBuf) *slog.Logger { return slog.New(slog.NewTextHandler(w, nil)) }

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

func stdioCall(t *testing.T, s *Stdio, tool, params string, o CallOptions) *mcp.Message {
	t.Helper()
	if params == "" {
		params = `{"name":"` + tool + `"}`
	}
	m, err := s.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(params), o)
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	return m
}

// echoModern is fromModernClient sent to the echo tool.
var echoModern = strings.Replace(fromModernClient, `"name":"t"`, `"name":"echo"`, 1)

func TestStdioModern(t *testing.T) {
	t.Parallel()
	s, log := stdioServer(t, "modern")
	info, err := s.Info(context.Background())
	if err != nil || info.Era != mcp.EraModern || info.Version != mcp.LatestModern {
		t.Fatalf("info = %+v %v", info, err)
	}
	echo := text(t, stdioCall(t, s, "", echoModern, CallOptions{}))
	if !strings.Contains(echo, `"name":"promptgate"`) || strings.Contains(echo, "agent") {
		t.Errorf("server saw %s", echo)
	}
	// Progress comes back under the client's own token; the server only
	// ever sees PromptGate's.
	var got []string
	m := stdioCall(t, s, "", `{"name":"progress","_meta":{"progressToken":"client-tok"}}`,
		CallOptions{Notify: func(n *mcp.Message) { got = append(got, string(n.Params)) }})
	if tok := text(t, m); !strings.HasPrefix(tok, `"pg-`) {
		t.Errorf("server-side token = %s", tok)
	}
	if len(got) != 1 || !strings.Contains(got[0], `"progressToken":"client-tok"`) {
		t.Errorf("relayed progress = %v", got)
	}
	if !strings.Contains(log.String(), "mcp server started") {
		t.Errorf("log = %s", log)
	}
}

func TestStdioLegacy(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"legacy", "silent"} {
		s, _ := stdioServer(t, mode, func(o *StdioOptions) { o.ProbeTimeout = 300 * time.Millisecond })
		info, err := s.Info(context.Background())
		if err != nil || info.Era != mcp.EraLegacy || info.Server.Name != "fake-stdio" {
			t.Fatalf("%s: info = %+v %v", mode, info, err)
		}
		if echo := text(t, stdioCall(t, s, "", echoModern, CallOptions{})); strings.Contains(echo, "protocolVersion") || !strings.Contains(echo, "progressToken") {
			t.Errorf("%s: legacy server saw modern metadata: %s", mode, echo)
		}
		if text(t, stdioCall(t, s, "ping", "", CallOptions{})) != "true" {
			t.Errorf("%s: a server's ping must be answered", mode)
		}
	}
}

func TestStdioEnvironment(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-must-not-leak")
	s, _ := stdioServer(t, "modern", func(o *StdioOptions) { o.Env["TOOL_TOKEN"] = "mine" })
	env := text(t, stdioCall(t, s, "env", "", CallOptions{}))
	if strings.Contains(env, "sk-must-not-leak") || !strings.Contains(env, "TOOL_TOKEN=mine") || !strings.Contains(env, "PATH=") {
		t.Errorf("environment = %s", env)
	}
}

func TestStdioCrashAndBackoff(t *testing.T) {
	t.Parallel()
	s, log := stdioServer(t, "modern")
	if _, err := s.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"crash"}`), CallOptions{}); !errors.Is(err, ErrExited) {
		t.Fatalf("crash = %v", err)
	}
	waitUntil(t, func() bool { return strings.Contains(log.String(), "mcp server exited") })
	if _, err := s.Info(context.Background()); err == nil || !strings.Contains(err.Error(), "next start in") {
		t.Errorf("right after a crash = %v", err)
	}
	time.Sleep(restartFirst + 100*time.Millisecond)
	if text(t, stdioCall(t, s, "", "", CallOptions{})) != "ok" {
		t.Error("the server must start again after the backoff")
	}
}

func TestStdioCancel(t *testing.T) {
	t.Parallel()
	s, _ := stdioServer(t, "modern")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := s.Call(ctx, mcp.MethodToolsCall, jsontext.Value(`{"name":"slow"}`), CallOptions{}); err == nil {
		t.Fatal("slow must time out")
	}
	waitUntil(t, func() bool {
		return strings.Contains(text(t, stdioCall(t, s, "cancelled", "", CallOptions{})), `"requestId"`)
	})
}

func TestStdioIdleStop(t *testing.T) {
	t.Parallel()
	s, log := stdioServer(t, "modern", func(o *StdioOptions) { o.IdleStop = 100 * time.Millisecond })
	stdioCall(t, s, "", "", CallOptions{})
	waitUntil(t, func() bool { return strings.Contains(log.String(), "stopped after idling") })
	stdioCall(t, s, "", "", CallOptions{})
	if strings.Count(log.String(), "mcp server started") != 2 || strings.Contains(log.String(), "exited") {
		t.Errorf("an idle stop is no crash and the next call starts it again:\n%s", log)
	}
}

func TestStdioNoiseAndPrettyJSON(t *testing.T) {
	t.Parallel()
	s, log := stdioServer(t, "modern")
	if text(t, stdioCall(t, s, "noise", "", CallOptions{})) != "ok" {
		t.Error("noise")
	}
	// stderr is read on its own goroutine: the line may land after the result.
	waitUntil(t, func() bool {
		return strings.Contains(log.String(), "non-MCP line") && strings.Contains(log.String(), "debug: handling noise")
	})
	pretty := "{\n  \"name\": \"echo\",\n  \"arguments\": {\"text\": \"a\\nb\"}\n}"
	if echo := text(t, stdioCall(t, s, "", pretty, CallOptions{})); !strings.Contains(echo, `a\nb`) {
		t.Errorf("echo = %s", echo)
	}
}

func TestStdioFailures(t *testing.T) {
	t.Parallel()
	s, _ := stdioServer(t, "modern", func(o *StdioOptions) { o.MaxBytes = 1 << 20 })
	if _, err := s.Call(context.Background(), mcp.MethodToolsCall, jsontext.Value(`{"name":"huge"}`), CallOptions{}); !errors.Is(err, ErrExited) {
		t.Errorf("huge = %v", err)
	}
	if _, err := NewStdio(StdioOptions{Command: "/nonexistent/mcp-server"}).Info(context.Background()); err == nil {
		t.Error("a missing command must fail")
	}
	s, log := stdioServer(t, "exit")
	if _, err := s.Info(context.Background()); !errors.Is(err, ErrExited) {
		t.Errorf("exit = %v", err)
	}
	waitUntil(t, func() bool { return strings.Contains(log.String(), "config missing") })
	_ = s.Close()
	if _, err := s.Info(context.Background()); !errors.Is(err, ErrClosed) {
		t.Errorf("after close = %v", err)
	}
}

func TestStdioConcurrentStart(t *testing.T) {
	t.Parallel()
	s, log := stdioServer(t, "legacy", func(o *StdioOptions) { o.ProbeTimeout = time.Second })
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() { stdioCall(t, s, "", "", CallOptions{}) })
	}
	wg.Wait()
	if n := strings.Count(log.String(), "mcp server started"); n != 1 {
		t.Errorf("started %d times", n)
	}
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("condition not met")
}
