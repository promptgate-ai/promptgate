// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/ops"
)

// DefaultWebhookTimeout bounds one delivery attempt.
const DefaultWebhookTimeout = Duration(10 * time.Second)

// MinWebhookSecret is the shortest signing secret accepted, in bytes.
const MinWebhookSecret = 24

// Webhook delivers operational events to a URL, signed per the
// Standard Webhooks specification.
type Webhook struct {
	URL string `yaml:"url" json:"url"`
	// Secret signs every delivery: "whsec_" and base64 (as Standard
	// Webhooks libraries generate), or any string of 24 bytes or more.
	Secret string `yaml:"secret" json:"-"`
	// Events selects event types: a type, a prefix such as budget.*, or
	// * for all (see promptgate events).
	Events []string `yaml:"events" json:"events"`
	// Headers go with every delivery, e.g. a receiver's own token.
	Headers map[string]string `yaml:"headers,omitempty" json:"-"`
	// Timeout bounds one attempt; default 10s.
	Timeout Duration `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	// Private allows a receiver on a private, loopback or link-local
	// address; off, such destinations are refused (SSRF).
	Private bool `yaml:"private,omitempty" json:"private,omitempty"`
	// Disabled keeps the entry; nothing is queued for it.
	Disabled bool `yaml:"disabled,omitempty" json:"disabled,omitempty"`
}

// webhookReserved are headers every delivery sets itself.
var webhookReserved = []string{"content-type", "content-length", "host", "user-agent", "webhook-id",
	"webhook-timestamp", "webhook-signature", "transfer-encoding", "connection"}

// SigningKey returns the key the secret stands for: the decoded bytes
// of a whsec_ secret, else the secret's own bytes.
func (w Webhook) SigningKey() ([]byte, error) {
	if b64, ok := strings.CutPrefix(w.Secret, "whsec_"); ok {
		key, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, errors.New("secret: whsec_ must be followed by base64")
		}
		if len(key) < MinWebhookSecret {
			return nil, fmt.Errorf("secret: the decoded key is %d bytes, at least %d needed", len(key), MinWebhookSecret)
		}
		return key, nil
	}
	if len(w.Secret) < MinWebhookSecret {
		return nil, fmt.Errorf("secret: at least %d bytes (or a whsec_ secret) — e.g. ${WEBHOOK_SECRET} from: openssl rand -base64 32", MinWebhookSecret)
	}
	return []byte(w.Secret), nil
}

// Wants reports whether the webhook takes events of type typ.
func (w Webhook) Wants(typ string) bool { return !w.Disabled && ops.MatchAny(w.Events, typ) }

func (c *Config) applyWebhookDefaults() {
	for name, w := range c.Webhooks {
		if w.Timeout == 0 {
			w.Timeout = DefaultWebhookTimeout
		}
		c.Webhooks[name] = w
	}
}

func (c *Config) validateWebhooks() []error {
	var errs []error
	for _, name := range sortedKeys(c.Webhooks) {
		where := "webhooks." + name
		if !mcpServerName.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: name must be lowercase letters, digits or '-' (max 32)", where))
		}
		for _, err := range c.Webhooks[name].validate() {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
	}
	return errs
}

func (w Webhook) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	u, err := url.Parse(w.URL)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		add("url %q must be an absolute http(s) URL", w.URL)
	case u.User != nil:
		add("url: credentials in the URL are not allowed — use headers with ${ENV}")
	}
	if _, err := w.SigningKey(); err != nil {
		errs = append(errs, err)
	}
	if len(w.Events) == 0 {
		add("events: name at least one event type, a prefix such as budget.*, or *")
	}
	for _, e := range w.Events {
		if err := ops.CheckPattern(e); err != nil {
			add("events: %v", err)
		}
	}
	for _, h := range sortedKeys(w.Headers) {
		switch {
		case !headerToken.MatchString(h):
			add("headers: %q is not a header name", h)
		case slices.Contains(webhookReserved, strings.ToLower(h)):
			add("headers: %s is set by every delivery itself", h)
		case strings.ContainsFunc(w.Headers[h], func(r rune) bool { return r < 0x20 && r != '\t' || r == 0x7f }):
			add("headers.%s: the value contains control characters (CR, LF, …)", h)
		}
	}
	if w.Timeout < Duration(time.Second) || w.Timeout > Duration(time.Minute) {
		add("timeout: between 1s and 1m")
	}
	return errs
}
