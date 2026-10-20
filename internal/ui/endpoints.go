// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/endpoint"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// epLocation is where an endpoint is defined: its own file in the
// endpoints directory, or under endpoints: in the config file.
type epLocation struct {
	File   string
	Path   []string // the mapping's key path in File; none for its own file
	Inline bool
}

// locate finds an endpoint's definition; a new one gets its own file.
func (u *UI) locate(name string) epLocation {
	cfg := u.opts.Snapshot().Config
	dir := cfg.EndpointsPath(u.opts.ConfigPath)
	for _, ext := range []string{".yaml", ".yml"} {
		if f := filepath.Join(dir, name+ext); exists(f) {
			return epLocation{File: f}
		}
	}
	if _, ok := cfg.Endpoints[name]; ok {
		return epLocation{File: u.opts.ConfigPath, Path: []string{"endpoints", name}, Inline: true}
	}
	return epLocation{File: filepath.Join(dir, name+".yaml")}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// epRow is one endpoint in the list.
type epRow struct {
	Name, Model, Version, Mode, Description  string
	Requests, Errors, P95, Cost              string
	Disabled, Schema, Sessions, Cache, Route bool
	Inline                                   bool
}

type endpointsPage struct {
	Rows  []epRow
	Dir   string
	Mount string
}

func (u *UI) endpoints(w http.ResponseWriter, r *http.Request, s *session) {
	snap := u.opts.Snapshot()
	stats, err := u.todayBy(r, "endpoint")
	if err != nil {
		u.fail(w, "endpoints", err)
		return
	}
	p := endpointsPage{Dir: snap.Config.EndpointsPath(u.opts.ConfigPath), Mount: snap.Config.Surfaces.AIGateway.Mount}
	for _, e := range snap.Endpoints.All() {
		c := e.Config
		row := epRow{Name: e.Slug, Model: c.Model, Version: e.Version, Mode: mode(e), Description: c.Description,
			Disabled: c.Disabled, Schema: c.OutputSchema != nil || c.InputSchema != nil, Sessions: c.Sessions != nil,
			Cache: c.Cache != nil, Route: len(c.Routes) > 0, Inline: u.locate(e.Slug).Inline,
			Requests: "0", Errors: "0", P95: "—", Cost: "$0.00"}
		if st, ok := stats[e.Slug]; ok {
			row.Requests, row.Errors, row.P95, row.Cost = count(st.Requests), count(st.Errors), millis(st.P95), usd(st.Cost)
		}
		p.Rows = append(p.Rows, row)
	}
	u.render(w, r, s, http.StatusOK, "endpoints", page{Title: "Endpoints", Active: "endpoints", Data: p})
}

func mode(e *endpoint.Endpoint) string {
	switch {
	case e.Input != nil:
		return "input schema"
	case e.Messages:
		return "messages"
	}
	return "variables"
}

// todayBy returns today's stats (in budgets.timezone) per group.
func (u *UI) todayBy(r *http.Request, by string) (map[string]store.Stat, error) {
	loc, _ := u.opts.Snapshot().Config.Budgets.Location() // validated on load
	now := u.now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	stats, err := u.opts.Requests.Stats(r.Context(), today, by)
	if err != nil {
		return nil, err
	}
	out := make(map[string]store.Stat, len(stats))
	for _, s := range stats {
		out[s.Group] = s
	}
	return out, nil
}

// lookupEndpoint finds a configured endpoint by the {name} in the path.
func (u *UI) lookupEndpoint(r *http.Request) (*endpoint.Endpoint, bool) {
	name := r.PathValue("name")
	if !config.ValidSlug(name) {
		return nil, false
	}
	return u.opts.Snapshot().Endpoints.Get(name)
}
