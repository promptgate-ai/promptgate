// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/oauth/presets"
)

// errNoOAuth: the request log, where tokens live, is off.
var errNoOAuth = errors.New("OAuth connections need the request log (logging.store), which is off")

// oauthStatuses lists the connections from the token store.
func (u *UI) oauthStatuses(r *http.Request) ([]oauth.Status, error) {
	if u.opts.OAuth == nil {
		return nil, errNoOAuth
	}
	return u.opts.OAuth.Statuses(r.Context())
}

// connRow is one connection in the list.
type connRow struct {
	oauth.Status
	Title   string // the preset's provider, or the MCP server
	Expires string
	UsedBy  []string // APIs and MCP servers that send its token
	Machine bool     // client credentials: nothing to consent to
}

type connectionsPage struct {
	Rows     []connRow
	Redirect string
	Error    string
	Notice   string
}

func (u *UI) connections(w http.ResponseWriter, r *http.Request, s *session) {
	cfg := u.opts.Snapshot().Config
	p := connectionsPage{Redirect: cfg.OAuthRedirect()}
	sts, err := u.oauthStatuses(r)
	if err != nil {
		p.Error = err.Error()
	}
	loc, _ := cfg.Budgets.Location()
	for _, st := range sts {
		row := connRow{Status: st, Title: st.Preset, Machine: st.Grant == config.GrantClientCredentials}
		if pr, ok := presets.Get(st.Preset); ok {
			row.Title = pr.Title
		}
		if !st.ExpiresAt.IsZero() {
			row.Expires = st.ExpiresAt.In(loc).Format("2 Jan 15:04")
		}
		row.UsedBy = usedBy(cfg, st.Name)
		p.Rows = append(p.Rows, row)
	}
	switch r.URL.Query().Get("done") {
	case "refreshed":
		p.Notice = "Renewed."
	case "disconnected":
		p.Notice = "Disconnected: the tokens were revoked where the provider supports it, and forgotten."
	case "connected":
		p.Notice = "Connected."
	}
	if msg := r.URL.Query().Get("error"); msg != "" {
		p.Error = msg
	}
	u.render(w, r, s, http.StatusOK, "connections", page{Title: "Connections", Active: "connections", Data: p})
}

// usedBy names the APIs and MCP servers that send a connection's token.
func usedBy(cfg *config.Config, conn string) []string {
	var out []string
	for _, n := range slices.Sorted(maps.Keys(cfg.APIs)) {
		if cfg.APIs[n].OAuth == conn {
			out = append(out, "API "+n)
		}
	}
	for _, n := range slices.Sorted(maps.Keys(cfg.MCP.Servers)) {
		sc := cfg.MCP.Servers[n]
		if sc.OAuth == conn || (sc.OAuth == config.OAuthAuto && config.MCPConnection(n) == conn) {
			out = append(out, "MCP server "+n)
		}
	}
	return out
}

// connectionAction connects, refreshes or disconnects a connection.
func (u *UI) connectionAction(w http.ResponseWriter, r *http.Request, s *session) {
	name, action := r.PathValue("name"), r.PathValue("action")
	cfg := u.opts.Snapshot().Config
	if action == "delete" {
		if _, ok := cfg.OAuth.Connections[name]; !ok {
			u.notFound(w, r, s)
			return
		}
		u.connectionDelete(w, r, s, name)
		return
	}
	if u.opts.OAuth == nil {
		http.Error(w, errNoOAuth.Error(), http.StatusConflict)
		return
	}
	back := func(err error, done string) {
		if err != nil {
			u.redirect(w, r, "/connections?error="+urlEscape(err.Error()))
			return
		}
		u.redirect(w, r, "/connections?done="+done)
	}
	switch action {
	case "connect":
		if c, ok := cfg.OAuth.Connections[name]; ok && c.Resolve().Grant == config.GrantClientCredentials {
			err := u.opts.OAuth.Refresh(r.Context(), name)
			u.audit(r, s.user, "oauth_connect", name)
			back(err, "connected")
			return
		}
		link, err := u.opts.OAuth.Begin(r.Context(), name, "ui:"+s.user, cfg.OAuthRedirect())
		if err != nil {
			back(err, "")
			return
		}
		http.Redirect(w, r, link, http.StatusSeeOther) // to the provider's consent page
	case "refresh":
		err := u.opts.OAuth.Refresh(r.Context(), name)
		back(err, "refreshed")
	case "disconnect":
		err := u.opts.OAuth.Disconnect(r.Context(), name)
		u.audit(r, s.user, "oauth_disconnect", name)
		back(err, "disconnected")
	default:
		u.notFound(w, r, s)
	}
}

// connectionTemplate starts a new connection, from a preset if one was
// picked.
func connectionTemplate(preset string) string {
	p, ok := presets.Get(preset)
	if !ok {
		return `# No preset: every endpoint set here.
authorize_url: https://auth.example.com/oauth/authorize
token_url: https://auth.example.com/oauth/token
client_id: ${EXAMPLE_CLIENT_ID}
client_secret: ${EXAMPLE_CLIENT_SECRET}
scopes: [read]
# grant: client_credentials   # machine to machine: no consent
`
	}
	var b strings.Builder
	fmt.Fprintf(&b, "preset: %s   # %s — %s\n", p.Name, p.Title, p.Docs)
	env := strings.ToUpper(strings.ReplaceAll(p.Name, "-", "_"))
	fmt.Fprintf(&b, "client_id: ${%s_CLIENT_ID}\nclient_secret: ${%s_CLIENT_SECRET}\n", env, env)
	if len(p.Scopes) > 0 {
		fmt.Fprintf(&b, "# scopes: [%s]   # the preset's default\n", strings.Join(p.Scopes, ", "))
	}
	if len(p.Fields) > 0 {
		b.WriteString("config:\n")
		for _, f := range slices.Sorted(maps.Keys(p.Fields)) {
			fmt.Fprintf(&b, "  %s: \"\"   # %s\n", f, p.Fields[f].Hint)
		}
	}
	return b.String()
}
