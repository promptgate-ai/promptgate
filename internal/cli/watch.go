// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/promptgate-ai/promptgate/internal/server"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
)

// watchInterval is how often the config, keys file and endpoints
// directory are checked.
var watchInterval = 2 * time.Second // variable so tests can shorten it

type stamp struct {
	mod    time.Time
	size   int64
	exists bool
}

func stampOf(path string) stamp {
	info, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	if info.IsDir() {
		return stampDir(path, info)
	}
	return stamp{mod: info.ModTime(), size: info.Size(), exists: true}
}

// stampDir folds a directory's files into one stamp: the newest
// modification time and the total size. Adding or removing a file
// changes the directory's own time.
func stampDir(path string, info os.FileInfo) stamp {
	st := stamp{mod: info.ModTime(), exists: true}
	entries, _ := os.ReadDir(path)
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || fi.IsDir() {
			continue
		}
		if fi.ModTime().After(st.mod) {
			st.mod = fi.ModTime()
		}
		st.size += fi.Size()
	}
	return st
}

// watchFiles polls files and signals trigger when any of them differs
// from last, the files as the running config was loaded from (taken
// right after loading, so a change made while the gateway starts isn't
// mistaken for the starting point). Polling two stat calls is cheaper
// than a file-notification dependency and behaves the same on Linux,
// macOS and Windows.
// The set can change on reload (lists name other files): a new set is
// stamped as found, the reload that changed it has read those files.
func watchFiles(ctx context.Context, w *watchSet, last []stamp, every time.Duration, trigger chan<- struct{}) {
	last = slices.Clone(last)
	paths := w.paths()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if now := w.paths(); !slices.Equal(now, paths) {
				paths, last = now, stamps(now)
				continue
			}
			changed := false
			for i, p := range paths {
				if s := stampOf(p); s != last[i] {
					last[i], changed = s, true
				}
			}
			if changed {
				select {
				case trigger <- struct{}{}:
				default: // a reload is already pending
				}
			}
		}
	}
}

// forwardSignals turns OS signals into reload triggers.
func forwardSignals(ctx context.Context, sigs <-chan os.Signal, trigger chan<- struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-sigs:
			signalOnce(trigger)
		}
	}
}

// signalOnce asks for a reload unless one is already pending.
func signalOnce(trigger chan<- struct{}) {
	select {
	case trigger <- struct{}{}:
	default:
	}
}

// watchReload rebuilds the snapshot when the watched files changed; a
// broken config keeps the previous one running. reqs are reloads the web
// UI asks for after writing a file: it gets the outcome, and the file
// watcher's trigger for that same change finds nothing new, so a save
// reloads once. forced (SIGHUP) reloads even unchanged files.
func (a *App) watchReload(ctx context.Context, srv *server.Server, log *slog.Logger, trigger, forced <-chan struct{},
	reqs <-chan chan error, w *watchSet, loaded func(*snapshot.Snapshot)) {
	reload := func() error {
		next, err := a.rebuild()
		if err != nil {
			log.Error("reload failed — keeping the running config", "err", err)
			return err
		}
		srv.Reload(next)
		if loaded != nil {
			loaded(next)
		}
		return nil
	}
	// current are the files as the last successful reload found them: a
	// trigger or request that finds them unchanged has nothing to load,
	// whichever of the two arrives first after a save.
	var current []stamp
	load := func(force bool) error {
		st := stamps(w.paths())
		if !force && current != nil && slices.Equal(st, current) {
			return nil
		}
		before := w.paths()
		current = st
		err := reload()
		switch {
		case err != nil:
			current = nil
		case !slices.Equal(w.paths(), before): // the reload watches other list files now
			current = stamps(w.paths())
		}
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-trigger:
			_ = load(false)
		case <-forced:
			_ = load(true)
		case reply := <-reqs:
			reply <- load(false)
		}
	}
}

func stamps(paths []string) []stamp {
	out := make([]stamp, len(paths))
	for i, p := range paths {
		out[i] = stampOf(p)
	}
	return out
}

// reloadNow asks watchReload for a reload and waits for its outcome.
func reloadNow(ctx context.Context, reqs chan<- chan error) error {
	reply := make(chan error, 1)
	select {
	case reqs <- reply:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-reply:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
