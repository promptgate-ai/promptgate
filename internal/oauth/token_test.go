// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package oauth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestTokenAnswers(t *testing.T) {
	var answer func(w http.ResponseWriter)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { answer(w) }))
	t.Cleanup(up.Close)
	e := newEnv(t)
	c := config.OAuthConnection{ClientID: "x", ClientSecret: "y", TokenURL: up.URL, TokenAuth: "post"}
	form := func(body string) func(w http.ResponseWriter) {
		return func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			_, _ = io.WriteString(w, body)
		}
	}
	answer = form("access_token=gho_abc&token_type=bearer&scope=repo&expires_in=3600")
	tr, err := e.m.post(context.Background(), c, up.URL, url.Values{})
	if err != nil || tr.AccessToken != "gho_abc" || seconds(tr.ExpiresIn) != 3600 {
		t.Errorf("form-encoded answer: %+v %v", tr, err)
	}
	// GitHub answers errors with 200.
	answer = form("error=bad_verification_code&error_description=The+code+is+wrong")
	_, err = e.m.post(context.Background(), c, up.URL, url.Values{})
	var pe *providerError
	if !errors.As(err, &pe) || pe.Code != "bad_verification_code" || pe.Description != "The code is wrong" {
		t.Errorf("error answer: %v", err)
	}
	answer = func(w http.ResponseWriter) { w.WriteHeader(502); _, _ = io.WriteString(w, "<html>bad gateway</html>") }
	if _, err := e.m.post(context.Background(), c, up.URL, url.Values{}); !errors.As(err, &pe) || pe.Status != 502 || invalidGrant(err) {
		t.Errorf("html 502: %v", err)
	}
	answer = func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
	}
	if _, err := e.m.post(context.Background(), c, up.URL, url.Values{}); !invalidGrant(err) {
		t.Errorf("invalid_grant: %v", err)
	}
	if seconds("7200") != 7200 || seconds(nil) != 0 || tokenType("MAC") != "MAC" || tokenType("BEARER") != "Bearer" {
		t.Error("helpers")
	}
}
