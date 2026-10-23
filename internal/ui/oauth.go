// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"html/template"
	"net/http"
	"net/url"

	"github.com/promptgate-ai/promptgate/internal/oauth"
)

// oauthBounce carries the provider's answer on to /oauth/complete. The
// provider's redirect is a cross-site navigation, which doesn't carry
// the SameSite=Strict session cookie; a navigation this page starts
// does. The code is single-use and bound to its state, so it may pass
// through the URL.
var oauthBounce = template.Must(template.New("bounce").Parse(`<!doctype html>
<meta charset="utf-8"><meta name="referrer" content="no-referrer">
<meta http-equiv="refresh" content="0;url={{.}}">
<title>PromptGate</title>
<p>Finishing the connection… <a href="{{.}}">continue</a></p>`))

// oauthCallback receives the provider's redirect.
func (u *UI) oauthCallback(w http.ResponseWriter, r *http.Request) {
	q := url.Values{}
	for _, k := range []string{"state", "code", "error", "error_description"} {
		if v := r.URL.Query().Get(k); v != "" {
			q.Set(k, v)
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	_ = oauthBounce.Execute(w, u.opts.Mount+"/oauth/complete?"+q.Encode())
}

// oauthResult is the outcome page's data.
type oauthResult struct {
	Connection string
	Error      string
}

// oauthComplete finishes an authorization for the signed-in user.
func (u *UI) oauthComplete(w http.ResponseWriter, r *http.Request, s *session) {
	w.Header().Set("Cache-Control", "no-store")
	if u.opts.OAuth == nil {
		u.render(w, r, s, http.StatusServiceUnavailable, "oauth", page{Title: "OAuth", Data: oauthResult{
			Error: "OAuth connections need the request log (logging.store)."}})
		return
	}
	q := r.URL.Query()
	name, err := u.opts.OAuth.Complete(r.Context(), oauth.Callback{State: q.Get("state"), Code: q.Get("code"),
		Error: q.Get("error"), ErrorDescr: q.Get("error_description")}, "ui:"+s.user)
	res, status := oauthResult{Connection: name}, http.StatusOK
	if err != nil {
		res.Error, status = err.Error(), http.StatusBadRequest
		u.opts.Log.Warn("oauth connect failed", "connection", name, "user", s.user, "err", err)
	} else {
		u.audit(r, s.user, "oauth_connect", name)
	}
	u.render(w, r, s, status, "oauth", page{Title: "OAuth", Data: res})
}
