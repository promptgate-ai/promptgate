// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"bufio"
	"encoding/json/jsontext"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// TestMain doubles as a stdio MCP server: started with PG_FAKE_MCP set,
// the test binary plays the server in that mode instead of testing.
func TestMain(m *testing.M) {
	if mode := os.Getenv("PG_FAKE_MCP"); mode != "" {
		fakeStdio(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeStdio(mode string) {
	switch mode {
	case "sleep":
		time.Sleep(time.Minute)
		return
	case "exit":
		fmt.Fprintln(os.Stderr, "cannot start: config missing")
		os.Exit(2)
	}
	stubborn := mode == "stubborn" || mode == "deaf" // outlive stdin closing
	if stubborn {
		if mode == "deaf" {
			signal.Ignore(syscall.SIGTERM)
		}
		mode = "modern"
	}
	var mu sync.Mutex
	send := func(m *mcp.Message) {
		b, _ := m.Encode()
		mu.Lock()
		_, _ = os.Stdout.Write(append(b, '\n'))
		mu.Unlock()
	}
	var (
		initialized = mode == "modern"
		cancelled   []string
		answers     = make(chan *mcp.Message, 1)
	)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 1<<16), 8<<20)
	for sc.Scan() {
		m, e := mcp.Decode(sc.Bytes())
		if e != nil {
			continue
		}
		switch {
		case m.Kind() == mcp.KindResult || m.Kind() == mcp.KindError:
			answers <- m
		case m.Method == mcp.MethodInitialized:
			initialized = true
		case m.Method == mcp.MethodCancelled:
			mu.Lock()
			cancelled = append(cancelled, string(m.Params))
			mu.Unlock()
		case m.Method == mcp.MethodDiscover:
			switch mode {
			case "modern":
				r, _ := mcp.NewResult(m.ID, jsontext.Value(`{"resultType":"complete","supportedVersions":["2026-07-28"],"capabilities":{"tools":{}}}`))
				send(r)
			case "legacy":
				send(mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
			} // "silent" says nothing before initialize
		case m.Method == mcp.MethodInitialize:
			if mode == "modern" {
				send(mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "Method not found")))
				continue
			}
			r, _ := mcp.NewResult(m.ID, mcp.InitializeResult{ProtocolVersion: mcp.Version20250618,
				Capabilities: jsontext.Value(`{}`), ServerInfo: mcp.Implementation{Name: "fake-stdio", Version: "1"}})
			send(r)
		case m.Method == mcp.MethodToolsCall && !initialized:
			send(mcp.NewError(m.ID, mcp.Errorf(-32000, "not initialized")))
		case m.Method == mcp.MethodToolsCall:
			go fakeTool(m, send, answers, func() string {
				mu.Lock()
				defer mu.Unlock()
				return strings.Join(cancelled, "|")
			})
		}
	}
	if stubborn {
		time.Sleep(time.Minute)
	}
}

func fakeTool(m *mcp.Message, send func(*mcp.Message), answers chan *mcp.Message, cancelled func() string) {
	p, _ := mcp.Call(m)
	text := "ok"
	switch p.Name {
	case "echo":
		text = string(m.Params)
	case "env":
		text = strings.Join(os.Environ(), "\n")
	case "progress":
		rm, _ := mcp.ReadMeta(m.Params)
		n, _ := mcp.NewNotification(mcp.MethodProgress, map[string]any{"progressToken": rm.ProgressToken, "progress": 1})
		send(n)
		text = string(rm.ProgressToken)
	case "slow":
		select {} // never answers; the client cancels
	case "cancelled":
		text = cancelled()
	case "crash":
		os.Exit(3)
	case "noise":
		fmt.Println("Server ready on stdio!")
		fmt.Fprintln(os.Stderr, "debug: handling noise")
	case "huge":
		fmt.Println(strings.Repeat("x", 2<<20))
		return
	case "ping":
		req, _ := mcp.NewRequest(jsontext.Value(`"s1"`), "ping", nil)
		send(req)
		a := <-answers
		text = fmt.Sprint(a.Kind() == mcp.KindResult)
	case "spawn":
		child := exec.Command(os.Args[0])
		child.Env = append(os.Environ(), "PG_FAKE_MCP=sleep")
		child.Stdout = os.Stdout // holds the pipe open, like npx's node
		_ = child.Start()
		text = fmt.Sprint(child.Process.Pid)
	}
	r, _ := mcp.NewResult(m.ID, map[string]any{"content": []map[string]string{{"type": "text", "text": text}}})
	send(r)
}

// stdioServer runs the test binary as a server in the given mode.
func stdioServer(t *testing.T, mode string, edit ...func(*StdioOptions)) (*Stdio, *syncBuf) {
	t.Helper()
	log := &syncBuf{}
	o := StdioOptions{Name: mode, Command: os.Args[0], Env: map[string]string{"PG_FAKE_MCP": mode},
		Timeout: 10 * time.Second, Log: newLogger(log)}
	for _, e := range edit {
		e(&o)
	}
	s := NewStdio(o)
	t.Cleanup(func() { _ = s.Close() })
	return s, log
}

// text is the first text block of a tools/call result.
func text(t *testing.T, m *mcp.Message) string {
	t.Helper()
	if m.Kind() != mcp.KindResult {
		t.Fatalf("not a result: %+v %+v", m, m.Error)
	}
	var r struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := jsonUnmarshal(m.Result, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("result %s: %v", m.Result, err)
	}
	return r.Content[0].Text
}
