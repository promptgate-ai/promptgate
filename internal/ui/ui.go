// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package ui is the embedded web UI: server-rendered html/template pages
// with a little vanilla JS, every asset inside the binary. It runs on its
// own listener (ui.listen) or under a path of the gateway's port
// (ui.mount), never mixed into the API routes.
package ui

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/event"
	"github.com/promptgate-ai/promptgate/internal/mcp/control"
	"github.com/promptgate-ai/promptgate/internal/metrics"
	"github.com/promptgate-ai/promptgate/internal/oauth"
	"github.com/promptgate-ai/promptgate/internal/snapshot"
	"github.com/promptgate-ai/promptgate/internal/store"
	"github.com/promptgate-ai/promptgate/internal/version"
)

// Options configure the UI.
type Options struct {
	// Mount is the path prefix when the UI shares the gateway's port
	// ("" on its own listener).
	Mount string
	Log   *slog.Logger
	// Accounts holds users and sessions; required.
	Accounts *store.Accounts
	// Audit records sign-ins and changes and shows the trail; required.
	Audit *audit.Log
	// Requests reads the request log for statistics; required.
	Requests *store.Reader
	// Snapshot returns the gateway's live config; required.
	Snapshot func() *snapshot.Snapshot
	// GatewayURL is where clients reach the gateway.
	GatewayURL string
	// MCP shows and steers the MCP gateway's servers; nil shows them
	// from the config alone.
	MCP MCPPanel
	// LogPath is the request log's file, for the settings page.
	LogPath string
	// Control runs the control tools the webhooks page shows and acts
	// with — the implementation MCP and the Management API share; nil
	// hides the page's data.
	Control *control.Control
	// Telemetry reports the OTLP exporter per signal (settings page);
	// nil without telemetry.
	Telemetry func() map[string]metrics.OTLPCounts
	// Started is when the gateway started.
	Started time.Time
	// SessionTTL ends an idle sign-in (default 12h).
	SessionTTL time.Duration
	// SecureCookies marks the session cookie Secure (HTTPS only).
	SecureCookies bool
	// TrustedProxies may name the client in X-Forwarded-For, for the
	// sign-in throttle and the audit trail.
	TrustedProxies []netip.Prefix
	// PasswordChanged runs after a user chose a new password.
	PasswordChanged func(user string)
	// ConfigPath is the config file the editor changes.
	ConfigPath string
	// CheckConfig validates a would-be config file like promptgate
	// validate; Reload makes the gateway load the written file.
	CheckConfig func(files config.Overlay) error
	Reload      func(context.Context) error
	// Gateway serves the API routes in-process, for the playground and
	// evals; Cost prices a request's event.
	Gateway http.Handler
	Cost    func(event.Event) (float64, bool)
	// OAuth completes the authorizations providers send back; nil when
	// the request log (where tokens live) is off.
	OAuth *oauth.Manager
	// Done ends live views when the gateway shuts down.
	Done <-chan struct{}
	// Now is the clock; tests set it.
	Now func() time.Time
}

// UI serves the web pages.
type UI struct {
	opts     Options
	assets   *assets
	pages    map[string]*pageTemplate
	throttle *throttle
	hashing  chan struct{} // bounds concurrent password hashing
	streams  chan struct{} // bounds open live views
	h        http.Handler
}

// page is what every template gets.
type page struct {
	Title   string
	Active  string // nav item key
	Nav     []navSection
	Version string
	User    string // signed-in user; "" on guest pages
	CSRF    string
	Guest   bool // sign-in pages: no navigation
	Flash   []flash
	Data    any
}

type flash struct{ Kind, Text string }

// done maps ?done=<key> after a redirect to its message; only these
// fixed texts can appear, never request input.
var done = map[string]string{
	"password":     "Your password was changed.",
	"config":       "Saved — the gateway runs the new config.",
	"unchanged":    "Nothing changed.",
	"endpoint":     "Saved — the gateway serves the new version.",
	"disabled":     "Disabled — the endpoint answers 404 until it is enabled.",
	"enabled":      "Enabled.",
	"deleted":      "Deleted. The previous file is kept in .promptgate-backups.",
	"restored":     "Restored — the gateway serves that version again.",
	"key":          "Saved — the gateway applies it to the next request.",
	"key_deleted":  "Deleted. Clients using it get 401 from now on.",
	"key_disabled": "Disabled — requests with it get 401 until it is enabled.",
	"key_enabled":  "Enabled.",
	"policy":       "Saved — the gateway applies it to the next request.",
	"user_removed": "Removed. Their sessions have ended.",
}

var bufs = sync.Pool{New: func() any { return new(bytes.Buffer) }}

// New builds the UI; templates and assets are checked here, so a broken
// build fails at start rather than on the first request.
func New(opts Options) (*UI, error) {
	if opts.Accounts == nil || opts.Audit == nil || opts.Requests == nil || opts.Snapshot == nil {
		return nil, errors.New("ui: accounts, audit, log and snapshot are required")
	}
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = 12 * time.Hour
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	a, err := loadAssets()
	if err != nil {
		return nil, err
	}
	u := &UI{opts: opts, assets: a, throttle: newThrottle(opts.Now), hashing: make(chan struct{}, 4), streams: make(chan struct{}, maxStreams)}
	if u.pages, err = u.parsePages(); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/{file}", a.serve)
	mux.HandleFunc("GET /login", u.loginPage)
	mux.HandleFunc("POST /login", u.login)
	mux.HandleFunc("GET "+config.OAuthCallbackPath, u.oauthCallback)
	mux.Handle("GET /oauth/complete", u.authed(u.oauthComplete))
	mux.Handle("POST /logout", u.authed(u.logout))
	mux.Handle("GET /account/password", u.authed(u.passwordPage))
	mux.Handle("POST /account/password", u.authed(u.changePassword))
	mux.Handle("GET /{$}", u.authed(u.home))
	mux.Handle("GET /logs", u.authed(u.logs))
	mux.Handle("GET /cost", u.authed(u.cost))
	mux.Handle("GET /cost.csv", u.authed(u.costCSV))
	mux.Handle("GET /webhooks", u.authed(u.webhooks))
	mux.Handle("GET /webhooks/deliveries/{id}", u.authed(u.webhookDelivery))
	mux.Handle("POST /webhooks/{name}/{action}", u.authed(u.webhookAction))
	mux.Handle("GET /endpoints", u.authed(u.endpoints))
	mux.Handle("GET /endpoints/new", u.authed(u.endpointEdit))
	mux.Handle("POST /endpoints/new", u.authed(u.endpointSave))
	mux.Handle("GET /endpoints/{name}", u.authed(u.endpointDetail))
	mux.Handle("GET /endpoints/{name}/edit", u.authed(u.endpointEdit))
	mux.Handle("POST /endpoints/{name}/edit", u.authed(u.endpointSave))
	mux.Handle("POST /endpoints/{name}/evals", u.authed(u.endpointEvals))
	mux.Handle("POST /endpoints/{name}/{action}", u.authed(u.endpointAction))
	mux.Handle("GET /mcp", u.authed(u.mcpList))
	mux.Handle("GET /mcp/new", u.authed(u.mcpEdit))
	mux.Handle("POST /mcp/new", u.authed(u.mcpSave))
	mux.Handle("GET /mcp/{name}", u.authed(u.mcpServer))
	mux.Handle("GET /mcp/{name}/edit", u.authed(u.mcpEdit))
	mux.Handle("POST /mcp/{name}/edit", u.authed(u.mcpSave))
	mux.Handle("POST /mcp/{name}/{action}", u.authed(u.mcpAction))
	mux.Handle("GET /apis", u.authed(u.apisList))
	mux.Handle("GET /apis/new", u.authed(u.apiEdit))
	mux.Handle("POST /apis/new", u.authed(u.apiSave))
	mux.Handle("GET /apis/{name}", u.authed(u.apiDetail))
	mux.Handle("GET /apis/{name}/edit", u.authed(u.apiEdit))
	mux.Handle("POST /apis/{name}/edit", u.authed(u.apiSave))
	mux.Handle("POST /apis/{name}/{action}", u.authed(u.apiAction))
	mux.Handle("GET /connections", u.authed(u.connections))
	mux.Handle("GET /connections/new", u.authed(u.connectionEdit))
	mux.Handle("POST /connections/new", u.authed(u.connectionSave))
	mux.Handle("GET /connections/{name}/edit", u.authed(u.connectionEdit))
	mux.Handle("POST /connections/{name}/edit", u.authed(u.connectionSave))
	mux.Handle("POST /connections/{name}/{action}", u.authed(u.connectionAction))
	mux.Handle("GET /playground", u.authed(u.playground))
	mux.Handle("POST /playground/run", u.authed(u.playRun))
	mux.Handle("GET /keys", u.authed(u.keys))
	mux.Handle("GET /keys/new", u.authed(u.keyNew))
	mux.Handle("POST /keys/new", u.authed(u.keySave))
	mux.Handle("GET /keys/{name}", u.authed(u.keyDetail))
	mux.Handle("POST /keys/{name}", u.authed(u.keySave))
	mux.Handle("POST /keys/{name}/{action}", u.authed(u.keyAction))
	mux.Handle("GET /policies/effective", u.authed(u.effectivePage))
	mux.Handle("GET /policies/guardrails", u.authed(u.guardrails))
	mux.Handle("POST /policies/guardrails", u.authed(u.guardrailsSave))
	mux.Handle("GET /policies/providers", u.authed(u.providersPage))
	mux.Handle("POST /policies/providers", u.authed(u.providersSave))
	mux.Handle("GET /policies/limits", u.authed(u.limitsPage))
	mux.Handle("POST /policies/limits", u.authed(u.limitsSave))
	mux.Handle("GET /policies/budgets", u.authed(u.budgetsPage))
	mux.Handle("POST /policies/budgets", u.authed(u.budgetsSave))
	mux.Handle("GET /settings", u.authed(u.settings))
	mux.Handle("GET /settings/licenses", u.authed(u.licenses))
	mux.Handle("POST /settings/users", u.authed(u.userAction))
	mux.Handle("POST /settings/users/{name}/{action}", u.authed(u.userAction))
	mux.Handle("GET /settings/audit", u.authed(u.auditLog))
	mux.Handle("GET /settings/audit/export", u.authed(u.auditExport))
	mux.Handle("GET /settings/pricing", u.authed(u.pricingView))
	mux.Handle("POST /settings/pricing", u.authed(u.pricingSave))
	mux.Handle("GET /config", u.authed(u.configEditor))
	mux.Handle("POST /config", u.authed(u.configSave))
	mux.Handle("GET /logs/stream", u.authed(u.logStream))
	mux.Handle("GET /logs/{id}", u.authed(u.logDetail))
	// Unknown paths need a sign-in too: they reveal nothing to strangers.
	mux.Handle("/", u.authed(u.notFound))
	var h http.Handler = mux
	if opts.Mount != "" {
		h = http.StripPrefix(opts.Mount, h)
	}
	// Browsers' cross-site form posts are refused before any handler runs.
	u.h = secure(http.NewCrossOriginProtection().Handler(h))
	return u, nil
}

// ServeHTTP implements http.Handler.
func (u *UI) ServeHTTP(w http.ResponseWriter, r *http.Request) { u.h.ServeHTTP(w, r) }

func (u *UI) now() time.Time { return u.opts.Now() }

// render executes a page for a signed-in user.
func (u *UI) render(w http.ResponseWriter, r *http.Request, s *session, status int, name string, p page) {
	p.User, p.CSRF = s.user, s.csrf
	if msg, ok := done[r.URL.Query().Get("done")]; ok {
		p.Flash = append(p.Flash, flash{"success", msg})
	}
	u.write(w, status, name, p)
}

// renderGuest shows the sign-in page.
func (u *UI) renderGuest(w http.ResponseWriter, status int, form loginForm) {
	u.write(w, status, "login", page{Title: "Sign in", Guest: true, Data: form})
}

// write executes a page into a buffer first, so a template error
// becomes a clean 500 instead of half a page.
func (u *UI) write(w http.ResponseWriter, status int, name string, p page) {
	t, ok := u.pages[name]
	if !ok {
		u.fail(w, "render", errors.New("unknown page "+name))
		return
	}
	p.Nav, p.Version = nav, version.Version
	buf := bufs.Get().(*bytes.Buffer)
	defer func() { buf.Reset(); bufs.Put(buf) }()
	if err := t.Execute(buf, p); err != nil {
		u.fail(w, "render "+name, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func (u *UI) notFound(w http.ResponseWriter, r *http.Request, s *session) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	u.render(w, r, s, http.StatusNotFound, "notfound", page{Title: "Not found"})
}
