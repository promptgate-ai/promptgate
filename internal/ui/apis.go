// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/store"
)

// apiRow is one API in the list.
type apiRow struct {
	Name, URL, Route, Auth string
	Private, Disabled      bool
	Requests, Errors       int64
	P50                    string
}

type apisPage struct {
	Rows       []apiRow
	GatewayURL string
	Connected  int // OAuth connections with a token
}

func (u *UI) apisList(w http.ResponseWriter, r *http.Request, s *session) {
	cfg := u.opts.Snapshot().Config
	gw := strings.TrimSuffix(u.opts.GatewayURL, "/") + cfg.Surfaces.APIGateway.Mount
	stats := map[string]store.Stat{}
	if all, err := u.opts.Requests.APIStats(r.Context(), startOfDay(u.now(), cfg), "api"); err == nil {
		for _, st := range all {
			stats[st.Group] = st
		}
	}
	p := apisPage{GatewayURL: gw}
	for _, n := range slices.Sorted(maps.Keys(cfg.APIs)) {
		a := cfg.APIs[n]
		st := stats[n]
		p.Rows = append(p.Rows, apiRow{Name: n, URL: a.URL, Route: gw + "/" + n + "/…", Auth: apiAuth(a),
			Private: a.Private, Disabled: a.Disabled, Requests: st.Requests, Errors: st.Errors, P50: millis(st.P50)})
	}
	if sts, err := u.oauthStatuses(r); err == nil {
		for _, st := range sts {
			if st.State == oauth.StateConnected {
				p.Connected++
			}
		}
	}
	u.render(w, r, s, http.StatusOK, "apis", page{Title: "APIs", Active: "apis", Data: p})
}

// apiAuth says how an API authenticates upstream, without values.
func apiAuth(a config.API) string {
	switch {
	case a.OAuth != "":
		return "OAuth " + a.OAuth
	case len(a.Headers.Set) > 0:
		return "headers " + strings.Join(slices.Sorted(maps.Keys(a.Headers.Set)), ", ")
	}
	return "none"
}

func startOfDay(now time.Time, cfg *config.Config) time.Time {
	loc, _ := cfg.Budgets.Location() // validated on load
	y, m, d := now.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// apiCall is one recent request on an API's page.
type apiCall struct {
	Time, Status, Tone, Method, Path, Key, Duration, Error string
	ID                                                     int64
}

type apiPage struct {
	Name, Route, Definition string
	API                     config.API
	Auth                    string
	Connection              *oauth.Status // the OAuth connection's state, if any
	Calls                   []apiCall
}

func (u *UI) apiDetail(w http.ResponseWriter, r *http.Request, s *session) {
	name := r.PathValue("name")
	snap := u.opts.Snapshot()
	a, ok := snap.Config.APIs[name]
	if !ok {
		u.notFound(w, r, s)
		return
	}
	p := apiPage{Name: name, API: a, Auth: apiAuth(a), Definition: u.apiDefinition(name),
		Route: strings.TrimSuffix(u.opts.GatewayURL, "/") + snap.Config.Surfaces.APIGateway.Mount + "/" + name + "/"}
	if a.OAuth != "" {
		if sts, err := u.oauthStatuses(r); err == nil {
			for _, st := range sts {
				if st.Name == a.OAuth {
					p.Connection = &st
				}
			}
		}
	}
	loc, _ := snap.Config.Budgets.Location()
	rows, _ := u.opts.Requests.Recent(r.Context(), store.Filter{Surface: "api", Provider: name}, 20)
	for _, row := range rows {
		v := viewRow(row, loc, u.now())
		p.Calls = append(p.Calls, apiCall{Time: v.Time, Status: v.Status, Tone: v.Tone, Method: row.Model, Path: row.Route,
			Key: row.Key, Duration: v.Duration, Error: row.Error, ID: row.ID})
	}
	u.render(w, r, s, http.StatusOK, "api", page{Title: name, Active: "apis", Data: p})
}

// apiDefinition is an API's entry as the file has it, header values
// that aren't ${ENV} references hidden.
func (u *UI) apiDefinition(name string) string {
	_, d, err := u.fileDoc()
	if err != nil {
		return ""
	}
	n := d.Get("apis", name)
	if n == nil {
		return ""
	}
	if set := d.Get("apis", name, "headers", "set"); set != nil {
		for j := 1; j < len(set.Content); j += 2 {
			if v := set.Content[j]; !strings.Contains(v.Value, "${") {
				v.Value, v.Style = "•••", 0
			}
		}
	}
	b, err := yaml.Marshal(n)
	if err != nil {
		return ""
	}
	return string(b)
}

// apiAction disables, enables or deletes an API.
func (u *UI) apiAction(w http.ResponseWriter, r *http.Request, s *session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	if _, ok := u.opts.Snapshot().Config.APIs[name]; !ok {
		u.notFound(w, r, s)
		return
	}
	path := []string{"apis", name}
	var change func(*configedit.Doc) error
	switch action {
	case "disable":
		change = func(d *configedit.Doc) error { return d.Set(true, append(path, "disabled")...) }
	case "enable":
		change = func(d *configedit.Doc) error { d.Delete(append(path, "disabled")...); return nil }
	case "delete":
		change = func(d *configedit.Doc) error { d.Delete(path...); return nil }
	default:
		u.notFound(w, r, s)
		return
	}
	f, d, err := u.fileDoc()
	if err == nil {
		err = change(d)
	}
	var raw []byte
	if err == nil {
		raw, err = d.Bytes()
	}
	if err != nil {
		u.fail(w, "api "+action, err)
		return
	}
	if msg, status := u.saveFile(r, s, f.Path, f.Hash, raw, "api_"+action, name); msg != "" {
		http.Error(w, msg, status)
		return
	}
	if action == "delete" {
		u.redirect(w, r, "/apis?done=deleted")
		return
	}
	u.redirect(w, r, "/apis/"+name)
}
