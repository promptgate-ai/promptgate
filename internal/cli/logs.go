// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/identity"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// followInterval is how often `logs --follow` polls for new rows.
var followInterval = 500 * time.Millisecond

// openLog opens the request log of the effective config, which it also
// returns.
func (a *App) openLog() (*store.Reader, *config.Config, error) {
	return a.openLogWith(false)
}

// openLogWith opens the log; keyed also opens encrypted request content
// (replay), which needs the secret key.
func (a *App) openLogWith(keyed bool) (*store.Reader, *config.Config, error) {
	l, err := a.load()
	if err != nil {
		return nil, nil, err
	}
	path, err := a.logPath(l.cfg)
	if err != nil {
		return nil, nil, err
	}
	if path == "" {
		return nil, nil, errors.New("the request log is disabled (logging.store: off)")
	}
	r, err := store.OpenReader(path)
	if err != nil || !keyed {
		return r, l.cfg, err
	}
	sealer, err := a.logSealer(l.path)
	if err != nil {
		r.Close()
		return nil, nil, err
	}
	r.SetSealer(sealer)
	return r, l.cfg, nil
}

// loggedUser is how the log stores id: as is, or hashed with
// users.log: hashed — so --user takes the id clients send either way.
func loggedUser(cfg *config.Config, id string) string {
	return identity.New(cfg.Users).Logged(identity.User{ID: id})
}

func newLogsCommand(app *App) *cobra.Command {
	var (
		f      store.Filter
		limit  int
		since  time.Duration
		follow bool
		asJSON bool
	)
	cmd := &cobra.Command{
		Use:   "logs",
		Short: "Show recent requests from the request log",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, cfg, err := app.openLog()
			if err != nil {
				return err
			}
			defer r.Close()
			if f.User != "" {
				f.User = loggedUser(cfg, f.User)
			}
			if since > 0 {
				f.Since = time.Now().Add(-since)
			}
			rows, err := r.Recent(cmd.Context(), f, limit)
			if err != nil {
				return err
			}
			slices.Reverse(rows) // print oldest first, like a log
			if err := printRows(app.Out, rows, asJSON); err != nil {
				return err
			}
			if !follow {
				return nil
			}
			return followLog(cmd.Context(), r, f, rows, func(more []store.Row) error { return printRows(app.Out, more, asJSON) })
		},
	}
	fl := cmd.Flags()
	fl.IntVarP(&limit, "lines", "n", 20, "number of requests to show")
	fl.DurationVar(&since, "since", 0, "only requests newer than this, e.g. 1h")
	fl.StringVar(&f.Provider, "provider", "", "filter by provider")
	fl.StringVar(&f.Model, "model", "", "filter by model")
	fl.StringVar(&f.Key, "key", "", "filter by pg_ key name")
	fl.StringVar(&f.User, "user", "", "filter by end user id")
	fl.StringVar(&f.Endpoint, "endpoint", "", "filter by AI Gateway endpoint")
	fl.StringVar(&f.Session, "session", "", "filter by endpoint session id")
	fl.StringVar(&f.Surface, "surface", "", "only model requests (ai), MCP gateway requests (mcp) or API Gateway requests (api)")
	fl.StringVar(&f.Status, "status", "", "filter by status code or class, e.g. 429 or 5xx")
	fl.BoolVarP(&follow, "follow", "f", false, "keep printing new requests")
	fl.BoolVar(&asJSON, "json", false, "one JSON object per line")
	cmd.AddCommand(newLogsShowCommand(app))
	return cmd
}

func followLog(ctx context.Context, r *store.Reader, f store.Filter, seen []store.Row, emit func([]store.Row) error) error {
	f.Follow = true
	if len(seen) > 0 {
		f.AfterID = seen[len(seen)-1].ID
	} else if latest, err := r.Recent(ctx, store.Filter{}, 1); err != nil {
		return err
	} else if len(latest) > 0 {
		f.AfterID = latest[0].ID // only what arrives from now on
	}
	t := time.NewTicker(followInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
		rows, err := r.Recent(ctx, f, 500)
		if ctx.Err() != nil {
			return nil // Ctrl-C while a query ran: a normal end, not an error
		}
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			f.AfterID = rows[len(rows)-1].ID
			if err := emit(rows); err != nil {
				return err
			}
		}
	}
}

type jsonRow struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	Route      string    `json:"route"`
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Key        string    `json:"key,omitempty"`
	User       string    `json:"user,omitempty"`
	Endpoint   string    `json:"endpoint,omitempty"`
	Version    string    `json:"endpoint_version,omitempty"`
	Rule       string    `json:"endpoint_route,omitempty"`
	Session    string    `json:"session,omitempty"`
	CacheHit   bool      `json:"cache_hit,omitempty"`
	Stream     bool      `json:"stream"`
	Status     int       `json:"status"`
	TTFBMs     float64   `json:"ttfb_ms"`
	DurationMs float64   `json:"duration_ms"`
	Bytes      int64     `json:"bytes"`
	Input      int64     `json:"input_tokens"`
	Output     int64     `json:"output_tokens"`
	Cache      int64     `json:"cache_tokens"`
	CostUSD    *float64  `json:"cost_usd"`
	Error      string    `json:"error,omitempty"`
	Fallback   string    `json:"fallback,omitempty"`
	Guard      string    `json:"guard,omitempty"`
	Surface    string    `json:"surface"`
}

func jsonOf(r store.Row) jsonRow {
	return jsonRow{r.ID, r.Time, r.Route, r.Provider, r.Model, r.Key, r.User, r.Endpoint, r.EndpointVersion, r.Rule, r.Session, r.CacheHit, r.Stream, r.Status,
		ms(r.TTFB), ms(r.Duration), r.Bytes, r.Input, r.Output, r.Cache, r.Cost, r.Error, r.Fallback, r.Guard, r.Surface}
}

func printRows(out io.Writer, rows []store.Row, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(out)
		for _, r := range rows {
			if err := enc.Encode(jsonOf(r)); err != nil {
				return err
			}
		}
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	for _, r := range rows {
		cost, tokens := "-", fmt.Sprintf("%d→%d", r.Input+r.Cache, r.Output)
		if r.Cost != nil {
			cost = fmt.Sprintf("$%.6f", *r.Cost)
		}
		if r.Surface != "ai" { // provider and model are server and tool, or API and method
			cost, tokens = "-", r.Surface
		}
		note := r.Error
		if r.Fallback != "" {
			note = strings.TrimSpace("after " + r.Fallback + "  " + note)
		}
		if r.Guard != "" && r.Error == "" { // a block's error already says why
			note = strings.TrimSpace(note + "  " + r.Guard)
		}
		who := r.Key
		if r.User != "" {
			who = strings.TrimSpace(who + " user=" + r.User)
		}
		if r.Endpoint != "" {
			who = strings.TrimSpace(who + " endpoint=" + r.Endpoint)
		}
		if r.Rule != "" {
			who += " route=" + r.Rule
		}
		if r.CacheHit {
			who += " cache=hit"
		}
		fmt.Fprintf(w, "#%d\t%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, r.Time.Format("2006-01-02 15:04:05"), r.Status,
			r.Provider, r.Model, fmtDur(r.TTFB), fmtDur(r.Duration), tokens, cost, who, note)
	}
	return w.Flush()
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func fmtDur(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%.1fms", ms(d))
	}
	return fmt.Sprintf("%.2fs", d.Seconds())
}
