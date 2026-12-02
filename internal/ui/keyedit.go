// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

// keyNameRe is what keys and UI users may be named.
var keyNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`)

// keyForm is the key editor's data.
type keyForm struct {
	New                  bool
	Name, Users, Error   string
	Providers, Endpoints []choiceBox // all there are, those of the key checked
	MCP                  []choiceBox // MCP servers (and endpoint), those of the key checked
	APIs                 []choiceBox // API Gateway APIs, those of the key checked
	MCPTools, Control    string      // single tools as server/tool, comma-separated; the control level
	Access, AccessMore   string      // the "*" level (full: unset); the other entries, ref=level, comma-separated
	Approve              string      // off, write or delete
	Row                  keyRow
	GatewayURL, Secret   string // Secret: a new key, shown once
	Rotated              bool
}

type choiceBox struct {
	Name    string
	Checked bool
}

func boxes(all, checked []string) []choiceBox {
	out := make([]choiceBox, 0, len(all))
	for _, n := range all {
		out = append(out, choiceBox{n, slices.Contains(checked, n)})
	}
	return out
}

// keyForm fills the form for a key (nil: a new one).
func (u *UI) keyForm(k *config.Key) keyForm {
	snap := u.opts.Snapshot()
	var providers, endpoints []string
	for _, p := range snap.Providers.All() {
		providers = append(providers, p.Name)
	}
	for _, e := range snap.Endpoints.All() {
		endpoints = append(endpoints, e.Slug)
	}
	slices.Sort(providers)
	var servers []string
	for n := range snap.Config.MCP.Servers {
		servers = append(servers, n)
	}
	slices.Sort(servers)
	if snap.Config.MCP.EndpointTools() && len(endpoints) > 0 {
		servers = append(servers, config.MCPEndpoints)
	}
	apis := slices.Sorted(maps.Keys(snap.Config.APIs))
	f := keyForm{New: k == nil, Users: string(config.UsersOptional), GatewayURL: u.opts.GatewayURL,
		Providers: boxes(providers, nil), Endpoints: boxes(endpoints, nil), MCP: boxes(servers, nil), APIs: boxes(apis, nil),
		Control: string(config.ControlNone), Access: string(config.AccessFull), Approve: string(config.ApproveOff)}
	if k != nil {
		f.Name, f.Users = k.Name, usersPolicy(k.Users)
		f.Providers, f.Endpoints, f.MCP = boxes(providers, k.Providers), boxes(endpoints, k.Endpoints), boxes(servers, k.MCP)
		f.APIs = boxes(apis, k.APIs)
		var tools []string
		for _, ref := range k.MCP {
			if strings.Contains(ref, "/") {
				tools = append(tools, ref)
			}
		}
		f.MCPTools = strings.Join(tools, ", ")
		if k.Control != "" {
			f.Control = string(k.Control)
		}
		var more []string
		for _, e := range config.AccessEntries(k.Access) {
			if l, ok := strings.CutPrefix(e, "*="); ok {
				f.Access = l
			} else {
				more = append(more, e)
			}
		}
		f.AccessMore = strings.Join(more, ", ")
		if k.Approve != "" {
			f.Approve = string(k.Approve)
		}
	}
	return f
}

func (u *UI) keyNew(w http.ResponseWriter, r *http.Request, s *session) {
	u.render(w, r, s, http.StatusOK, "key", page{Title: "New key", Active: "keys", Data: u.keyForm(nil)})
}

// findKey looks a key up in the live config.
func (u *UI) findKey(name string) (config.Key, bool) {
	keys := u.opts.Snapshot().Config.Keys
	i := slices.IndexFunc(keys, func(k config.Key) bool { return k.Name == name })
	if i < 0 {
		return config.Key{}, false
	}
	return keys[i], true
}

func (u *UI) keyDetail(w http.ResponseWriter, r *http.Request, s *session) {
	k, ok := u.findKey(r.PathValue("name"))
	if !ok {
		u.notFound(w, r, s)
		return
	}
	u.renderKey(w, r, s, http.StatusOK, k, u.keyForm(&k))
}

func (u *UI) renderKey(w http.ResponseWriter, r *http.Request, s *session, status int, k config.Key, f keyForm) {
	_, fileKeys, err := u.keysFile()
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	stats, err := u.todayBy(r, "key")
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	last, err := u.opts.Requests.LastDays(r.Context())
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	f.Row = u.viewKey(k, fileKeys, stats[k.Name].Requests, stats[k.Name].Cost, last[k.Name])
	u.render(w, r, s, status, "key", page{Title: k.Name, Active: "keys", Data: f})
}

// keySave creates a key, or changes what an existing one may do.
func (u *UI) keySave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	name, isNew := r.PathValue("name"), r.PathValue("name") == ""
	if isNew {
		name = r.PostFormValue("name")
	}
	k := config.Key{Name: name, Providers: r.PostForm["provider"], Endpoints: r.PostForm["endpoint"],
		Users: config.UserPolicy(r.PostFormValue("users")), MCP: postedMCP(r), APIs: r.PostForm["api"], Control: config.ControlLevel(r.PostFormValue("control"))}
	if k.Users == config.UsersOptional {
		k.Users = "" // the default stays out of keys.yaml
	}
	if k.Control == config.ControlNone {
		k.Control = ""
	}
	access, accessErr := postedAccess(r)
	k.Access = access
	if a := config.AccessClass(r.PostFormValue("approve")); a != config.ApproveOff {
		k.Approve = a
	}
	f := u.keyForm(&k)
	f.New = isNew
	if accessErr != nil {
		f.AccessMore = r.PostFormValue("access_more")
	}
	fail := func(status int, msg string) {
		f.Error = msg
		if isNew {
			u.render(w, r, s, status, "key", page{Title: "New key", Active: "keys", Data: f})
			return
		}
		u.renderKey(w, r, s, status, k, f)
	}
	if accessErr != nil {
		fail(http.StatusUnprocessableEntity, "What it may do: "+accessErr.Error())
		return
	}
	file, keys, err := u.keysFile()
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	i := slices.IndexFunc(keys, func(x config.Key) bool { return x.Name == name })
	_, exists := u.findKey(name)
	var secret string
	switch {
	case isNew && !keyNameRe.MatchString(name):
		fail(http.StatusUnprocessableEntity, "Names use letters, digits, . _ @ and -, up to 64 characters.")
		return
	case isNew && exists:
		fail(http.StatusUnprocessableEntity, "A key named "+name+" exists already.")
		return
	case !isNew && !exists:
		u.notFound(w, r, s)
		return
	case !isNew && i < 0:
		fail(http.StatusUnprocessableEntity, "This key is defined in the config file; change it there.")
		return
	case isNew:
		plain, hash, err := auth.Generate()
		if err != nil {
			u.fail(w, "key", err)
			return
		}
		k.Hash, secret = hash, plain
		keys = append(keys, k)
	default:
		// What the form doesn't show stays as it was.
		k.Hash, k.Disabled = keys[i].Hash, keys[i].Disabled
		keys[i] = k
	}
	raw, err := config.KeysFileBytes(keys)
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	action := map[bool]string{true: "key_create", false: "key_update"}[isNew]
	if msg, status := u.saveFile(r, s, file.Path, file.Hash, raw, action, name); msg != "" {
		fail(status, msg)
		return
	}
	if secret != "" {
		u.showSecret(w, r, s, name, secret, false)
		return
	}
	u.redirect(w, r, "/keys/"+name+"?done=key")
}

// showSecret shows a new key once; it is never stored or put in a URL.
func (u *UI) showSecret(w http.ResponseWriter, r *http.Request, s *session, name, secret string, rotated bool) {
	f := u.keyForm(nil)
	f.Name, f.Secret, f.Rotated = name, secret, rotated
	u.render(w, r, s, http.StatusOK, "key_secret", page{Title: name, Active: "keys", Data: f})
}

// keyAction disables, enables, rotates or deletes a key of the keys file.
func (u *UI) keyAction(w http.ResponseWriter, r *http.Request, s *session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	file, keys, err := u.keysFile()
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	i := slices.IndexFunc(keys, func(x config.Key) bool { return x.Name == name })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	var secret, done string
	switch action {
	case "disable", "enable":
		keys[i].Disabled, done = action == "disable", "key_"+action+"d"
	case "rotate":
		plain, hash, err := auth.Generate()
		if err != nil {
			u.fail(w, "key", err)
			return
		}
		keys[i].Hash, secret = hash, plain
	case "delete":
		keys, done = slices.Delete(keys, i, i+1), "key_deleted"
	default:
		http.NotFound(w, r)
		return
	}
	raw, err := config.KeysFileBytes(keys)
	if err != nil {
		u.fail(w, "keys", err)
		return
	}
	if msg, status := u.saveFile(r, s, file.Path, file.Hash, raw, "key_"+action, name); msg != "" {
		http.Error(w, msg, status)
		return
	}
	switch {
	case secret != "":
		u.showSecret(w, r, s, name, secret, true)
	case action == "delete":
		u.redirect(w, r, "/keys?done="+done)
	default:
		u.redirect(w, r, "/keys/"+name+"?done="+done)
	}
}
