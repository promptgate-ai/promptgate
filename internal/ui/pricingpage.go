// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/pricing"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

// maxPriceRows bounds the price table shown at once.
const maxPriceRows = 200

type pricingPage struct {
	Query, Base, Error string
	Rows               []priceRow
	Matches, Total     int
	Unpriced           []priceRow
	Form               map[string]string // the override being set
}

type priceRow struct {
	Key, Input, Output, CacheRead, CacheWrite, Requests string
	Override                                            bool
}

func dollars(v float64) string {
	if v == 0 {
		return "—"
	}
	return "$" + strconv.FormatFloat(v, 'f', -1, 64)
}

func (u *UI) pricingData(r *http.Request, query string) (*pricingPage, error) {
	snap := u.opts.Snapshot()
	p := &pricingPage{Query: query, Total: snap.Pricing.Len(), Form: map[string]string{}}
	q := strings.ToLower(strings.TrimSpace(query))
	snap.Pricing.Each(func(prov, model string, pr pricing.Price) {
		key := prov + "/" + model
		if q != "" && !strings.Contains(strings.ToLower(key), q) {
			return
		}
		p.Matches++
		_, own := snap.Config.Pricing[key]
		if len(p.Rows) < maxPriceRows {
			p.Rows = append(p.Rows, priceRow{Key: key, Input: dollars(pr.Input), Output: dollars(pr.Output),
				CacheRead: dollars(pr.CacheRead), CacheWrite: dollars(pr.CacheWrite), Override: own})
		}
	})
	loc, _ := snap.Config.Budgets.Location() // validated on load
	now := u.now().In(loc)
	groups, err := u.opts.Requests.Unpriced(r.Context(), now.AddDate(0, 0, -30).Format(time.DateOnly), now.Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		p.Unpriced = append(p.Unpriced, priceRow{Key: g.Key + "/" + g.Group, Requests: count(g.Unpriced)})
	}
	return p, nil
}

func (u *UI) pricingView(w http.ResponseWriter, r *http.Request, s *session) {
	p, err := u.pricingData(r, r.URL.Query().Get("q"))
	if err != nil {
		u.fail(w, "pricing", err)
		return
	}
	if f, err := configedit.Read(u.opts.ConfigPath); err == nil {
		p.Base = f.Hash
	}
	p.Form["key"] = r.URL.Query().Get("set")
	u.render(w, r, s, http.StatusOK, "pricing", page{Title: "Prices", Active: "pricing", Data: p})
}

// pricingSave sets or removes a price override under pricing:.
func (u *UI) pricingSave(w http.ResponseWriter, r *http.Request, s *session) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	p, err := u.pricingData(r, r.PostFormValue("q"))
	if err != nil {
		u.fail(w, "pricing", err)
		return
	}
	p.Base = r.PostFormValue("base")
	key := strings.TrimSpace(r.PostFormValue("key"))
	for _, k := range []string{"key", "input", "output", "cache_read", "cache_write"} {
		p.Form[k] = strings.TrimSpace(r.PostFormValue(k))
	}
	remove := r.PostFormValue("remove") != ""
	show := func(status int, msg string, _ []textdiff.Line, _, _ int, _ bool) {
		p.Error = msg
		u.render(w, r, s, status, "pricing", page{Title: "Prices", Active: "pricing", Data: p})
	}
	change := func(d *configedit.Doc) error {
		prov, model, ok := strings.Cut(key, "/")
		if !ok || prov == "" || model == "" {
			return fmt.Errorf("name the model as provider/model, e.g. openai/gpt-4.1-mini")
		}
		if remove {
			d.Delete("pricing", key)
			if n := d.Get("pricing"); n != nil && n.Kind == yaml.MappingNode && len(n.Content) == 0 {
				d.Delete("pricing")
			}
			return nil
		}
		var keys []string
		vals := map[string]*yaml.Node{}
		for _, f := range []string{"input", "output", "cache_read", "cache_write"} {
			v := strings.TrimPrefix(p.Form[f], "$")
			if v == "" {
				continue
			}
			x, err := strconv.ParseFloat(v, 64)
			if err != nil || x < 0 {
				return fmt.Errorf("%s: %q is not a price in USD per million tokens", f, p.Form[f])
			}
			n, _ := configedit.Node(x)
			keys, vals[f] = append(keys, f), n
		}
		if len(keys) == 0 {
			return fmt.Errorf("set at least the input or output price")
		}
		m := mappingOf(keys, vals)
		m.Style = yaml.FlowStyle
		return d.Merge(m, "pricing", key)
	}
	r.PostForm.Set("action", "save")
	action := map[bool]string{true: "price_remove", false: "price_set"}[remove]
	if u.editConfig(w, r, s, p.Base, change, action, key, show) {
		u.redirect(w, r, "/settings/pricing?done=policy&q="+url.QueryEscape(key))
	}
}
