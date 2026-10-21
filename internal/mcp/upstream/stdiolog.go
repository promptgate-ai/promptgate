// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package upstream

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

// inherited are the only variables a server gets from PromptGate's own
// environment: enough to find programs and a home, nothing secret.
// Provider keys and the like stay with PromptGate; what a server needs
// is listed under its env: in the config.
var inherited = []string{
	"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "TMPDIR", "TZ",
	// Windows: programs, profiles, temp and the shell need these.
	"PATHEXT", "SystemRoot", "SystemDrive", "WINDIR", "ComSpec", "USERPROFILE",
	"APPDATA", "LOCALAPPDATA", "ProgramData", "ProgramFiles", "TEMP", "TMP",
}

// environ is a server's environment: the inherited basics plus its own.
func environ(own map[string]string) []string {
	env := make([]string, 0, len(inherited)+len(own))
	for _, k := range inherited {
		if v, ok := os.LookupEnv(k); ok {
			if _, mine := own[k]; !mine {
				env = append(env, k+"="+v)
			}
		}
	}
	for k, v := range own {
		env = append(env, k+"="+v)
	}
	if runtime.GOOS == "windows" {
		// Windows looks variables up case-insensitively; keep the first.
		seen := map[string]bool{}
		out := env[:0]
		for _, kv := range env {
			k, _, _ := strings.Cut(kv, "=")
			if !seen[strings.ToUpper(k)] {
				seen[strings.ToUpper(k)] = true
				out = append(out, kv)
			}
		}
		env = out
	}
	return env
}

// logStderr writes the server's stderr to PromptGate's log, line by line,
// shortened and rate-limited: a chatty server must not flood the log.
func (s *Stdio) logStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			s.stderr.log(s.o.Log, slog.LevelInfo, "mcp server stderr", "server", s.o.Name, "line", clip([]byte(line)))
		}
	}
	// A line beyond the buffer stops the scanner; keep draining, or the
	// server blocks writing to a full pipe.
	_, _ = io.Copy(io.Discard, r)
}

// clip shortens a line for the log.
func clip(b []byte) string {
	const max = 2000
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}

// limiter lets a burst of lines through per window and counts the rest.
type limiter struct {
	mu      sync.Mutex
	start   time.Time
	n       int
	dropped int
}

const (
	logBurst  = 50
	logWindow = 10 * time.Second
)

func (l *limiter) log(log *slog.Logger, level slog.Level, msg string, args ...any) {
	if log == nil {
		return
	}
	l.mu.Lock()
	now := time.Now()
	if now.Sub(l.start) > logWindow {
		if l.dropped > 0 {
			log.Warn("mcp server output suppressed", append(args[:2:2], "lines", l.dropped)...)
		}
		l.start, l.n, l.dropped = now, 0, 0
	}
	l.n++
	ok := l.n <= logBurst
	if !ok {
		l.dropped++
	}
	l.mu.Unlock()
	if ok {
		log.Log(context.Background(), level, msg, args...)
	}
}
