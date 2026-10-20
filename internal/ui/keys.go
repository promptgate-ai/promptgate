// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
)

// keyRow is one pg_ key as the UI shows it — never its secret, which
// isn't stored.
type keyRow struct {
	Name, Providers, Endpoints, Users, LastUsed, Requests, Spend string
	Disabled, Inline                                             bool
}

type keysPage struct {
	Rows []keyRow
	File string
}

// keysFile reads the keys file as the UI edits it.
func (u *UI) keysFile() (*configedit.File, []config.Key, error) {
	f, err := configedit.Read(u.opts.Snapshot().Config.KeysPath(u.opts.ConfigPath))
	if err != nil {
		return nil, nil, err
	}
	keys, err := config.ParseKeysFile(f.Raw)
	return f, keys, err
}

func allOr(list []string) string {
	if len(list) == 0 {
		return "all"
	}
	return strings.Join(list, ", ")
}

func usersPolicy(p config.UserPolicy) string {
	if p == "" {
		return string(config.UsersOptional)
	}
	return string(p)
}

func (u *UI) keys(w http.ResponseWriter, r *http.Request, s *session) {
	f, fileKeys, err := u.keysFile()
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
	p := keysPage{File: f.Path}
	for _, k := range u.opts.Snapshot().Config.Keys {
		p.Rows = append(p.Rows, u.viewKey(k, fileKeys, stats[k.Name].Requests, stats[k.Name].Cost, last[k.Name]))
	}
	slices.SortFunc(p.Rows, func(a, b keyRow) int { return strings.Compare(a.Name, b.Name) })
	u.render(w, r, s, http.StatusOK, "keys", page{Title: "Keys", Active: "keys", Data: p})
}

func (u *UI) viewKey(k config.Key, fileKeys []config.Key, requests int64, spend float64, lastDay string) keyRow {
	row := keyRow{Name: k.Name, Providers: allOr(k.Providers), Endpoints: allOr(k.Endpoints), Users: usersPolicy(k.Users),
		Disabled: k.Disabled, Requests: count(requests), Spend: usd(spend), LastUsed: "never",
		Inline: !slices.ContainsFunc(fileKeys, func(f config.Key) bool { return f.Name == k.Name })}
	if lastDay != "" {
		loc, _ := u.opts.Snapshot().Config.Budgets.Location() // validated on load
		now := u.now().In(loc)
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		if d, err := time.ParseInLocation(time.DateOnly, lastDay, loc); err == nil {
			switch n := int(today.Sub(d).Hours()/24 + 0.5); n {
			case 0:
				row.LastUsed = "today"
			case 1:
				row.LastUsed = "yesterday"
			default:
				row.LastUsed = fmt.Sprintf("%d days ago", n)
			}
		}
	}
	return row
}
