// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
	"github.com/promptgate-ai/promptgate/internal/mcp"
)

// ErrExited: the server process ended while a call was waiting.
var ErrExited = errors.New("mcp server process exited")

// proc is one running server process.
type proc struct {
	cmd     *exec.Cmd
	grp     *group
	stdin   *os.File
	out     *os.File // read end of stdout, closed to unblock the reader
	wmu     sync.Mutex
	mu      sync.Mutex
	pending map[string]chan *mcp.Message
	routes  map[string]route // PromptGate's progress tokens
	err     error            // why it ended; set before done closes
	done    chan struct{}
	info    Info
	started time.Time
}

// route sends a server's progress back to the client that asked for it,
// under the client's own token.
type route struct {
	token  jsontext.Value
	notify func(*mcp.Message)
}

// spawn starts the process and its reader. Nothing has been said yet.
func (s *Stdio) spawn() (*proc, error) {
	o := s.o
	cmd := exec.Command(o.Command, o.Args...)
	cmd.Dir, cmd.Env = o.Dir, environ(o.Env)
	prepare(cmd)
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		closeAll(inR, inW)
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		closeAll(inR, inW, outR, outW)
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	err = cmd.Start()
	closeAll(inR, outW, errW) // the child holds its ends now
	if err != nil {
		closeAll(inW, outR, errR)
		return nil, fmt.Errorf("start %s: %w", o.Command, err)
	}
	p := &proc{cmd: cmd, stdin: inW, out: outR, pending: map[string]chan *mcp.Message{},
		routes: map[string]route{}, done: make(chan struct{}), started: time.Now()}
	if p.grp, err = newGroup(cmd); err != nil {
		_ = cmd.Process.Kill()
		closeAll(inW, outR, errR)
		_ = cmd.Wait()
		return nil, fmt.Errorf("start %s: %w", o.Command, err)
	}
	read := make(chan error, 1)
	go func() { read <- p.read(s, outR) }()
	go s.logStderr(errR)
	go p.wait(s, read, errR)
	return p, nil
}

func closeAll(fs ...*os.File) {
	for _, f := range fs {
		_ = f.Close()
	}
}

// wait reaps the process. A grandchild may keep stdout open after the
// server exited; the reader gets two seconds, then its pipe is closed.
func (p *proc) wait(s *Stdio, read chan error, errR *os.File) {
	werr := p.cmd.Wait()
	p.grp.kill() // whatever the server left running in its group
	var rerr error
	select {
	case rerr = <-read:
	case <-time.After(2 * time.Second):
		_ = p.out.Close()
		rerr = <-read
	}
	_ = errR.Close()
	p.grp.release()
	err := ErrExited
	if rerr != nil && !errors.Is(rerr, os.ErrClosed) {
		err = fmt.Errorf("%w: %v", ErrExited, rerr)
	} else if werr != nil {
		err = fmt.Errorf("%w: %v", ErrExited, werr)
	}
	p.mu.Lock()
	p.err = err
	p.pending, p.routes = nil, nil
	p.mu.Unlock()
	close(p.done)
	s.exited(p)
}

// read dispatches the server's messages, one per line. A line longer
// than MaxBytes can't be resynchronised: the server is stopped.
func (p *proc) read(s *Stdio, r io.Reader) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	for {
		chunk, err := br.ReadSlice('\n')
		line = append(line, chunk...)
		if int64(len(line)) > s.o.MaxBytes {
			p.grp.kill()
			return ErrTooLarge
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			return ignoreEOF(err)
		}
		if l := bytes.TrimSpace(line); len(l) > 0 {
			p.dispatch(s, l)
		}
		line = line[:0]
	}
}

func ignoreEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (p *proc) dispatch(s *Stdio, line []byte) {
	m, e := mcp.Decode(line)
	if e != nil {
		s.noise.log(s.o.Log, slog.LevelWarn, "mcp server wrote a non-MCP line to stdout", "server", s.o.Name, "line", clip(line))
		return
	}
	switch m.Kind() {
	case mcp.KindResult, mcp.KindError:
		key, _ := mcp.IDKey(m.ID)
		p.mu.Lock()
		ch := p.pending[key]
		delete(p.pending, key)
		p.mu.Unlock()
		if ch != nil {
			ch <- m
		}
	case mcp.KindNotification:
		p.progress(m)
	case mcp.KindRequest: // legacy servers only
		var resp *mcp.Message
		if m.Method == mcp.MethodPing {
			resp, _ = mcp.NewResult(m.ID, nil)
		} else {
			resp = mcp.NewError(m.ID, mcp.Errorf(mcp.CodeMethodNotFound, "PromptGate does not forward %s", m.Method))
		}
		go func() { _ = p.write(resp) }()
	}
}

// progress relays a progress notification under the client's token.
func (p *proc) progress(m *mcp.Message) {
	if m.Method != mcp.MethodProgress || len(m.Params) == 0 {
		return
	}
	var f [1]jsonsniff.Field
	if jsonsniff.FindInto(m.Params, f[:], "progressToken") != nil || !f[0].Found {
		return
	}
	key, _ := mcp.IDKey(jsontext.Value(f[0].Raw(m.Params)))
	p.mu.Lock()
	r, ok := p.routes[key]
	p.mu.Unlock()
	if !ok || r.notify == nil {
		return
	}
	params, err := jsonsniff.Set(m.Params, "progressToken", r.token)
	if err != nil {
		return
	}
	r.notify(&mcp.Message{JSONRPC: "2.0", Method: m.Method, Params: params})
}

// write sends one message as one line. JSON a client sent may be
// pretty-printed; a newline inside would split the message, so it is
// compacted.
func (p *proc) write(m *mcp.Message) error {
	b, err := m.Encode()
	if err != nil {
		return err
	}
	if bytes.IndexByte(b, '\n') >= 0 || bytes.IndexByte(b, '\r') >= 0 {
		v := jsontext.Value(b)
		if err := v.Compact(); err != nil {
			return err
		}
		b = v
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(b, '\n'))
	return err
}

// request sends a request and waits for its response. A call the caller
// gives up on is cancelled at the server — except handshake requests: a
// legacy server must not hear about a probe before initialize.
func (p *proc) request(ctx context.Context, m *mcp.Message, r *route, ourToken jsontext.Value, cancelable bool) (*mcp.Message, error) {
	key, _ := mcp.IDKey(m.ID)
	tkey, _ := mcp.IDKey(ourToken)
	ch := make(chan *mcp.Message, 1)
	p.mu.Lock()
	if p.pending == nil {
		p.mu.Unlock()
		return nil, p.err
	}
	p.pending[key] = ch
	if r != nil {
		p.routes[tkey] = *r
	}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.pending != nil {
			delete(p.pending, key)
			delete(p.routes, tkey)
		}
		p.mu.Unlock()
	}()
	if err := p.write(m); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrExited, err)
	}
	select {
	case resp := <-ch:
		return resp, nil
	case <-p.done:
		return nil, p.err
	case <-ctx.Done():
		if !cancelable {
			return nil, ctx.Err()
		}
		n, _ := mcp.NewNotification(mcp.MethodCancelled, map[string]any{"requestId": m.ID, "reason": "cancelled by PromptGate"})
		go func() { _ = p.write(n) }()
		return nil, ctx.Err()
	}
}

// stop ends the process: stdin closed first (the spec's polite way),
// then SIGTERM to the group, then SIGKILL.
func (p *proc) stop() {
	_ = p.stdin.Close()
	for _, step := range []func(){nil, p.grp.stop, p.grp.kill} {
		if step != nil {
			step()
		}
		select {
		case <-p.done:
			return
		case <-time.After(2 * time.Second):
		}
	}
	<-p.done
}
