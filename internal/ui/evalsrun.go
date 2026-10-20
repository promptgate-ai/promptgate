// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"github.com/promptgate-ai/promptgate/internal/evals"
)

// evalView is an endpoint's test cases and, after a run, their results.
type evalView struct {
	File    string
	Cases   int
	Error   string
	Ran     bool
	Passed  int
	Results []evalRow
}

type evalRow struct {
	Name, Answer, Latency, Tokens string
	Pass                          bool
	Problems                      []string
}

// evalInfo reads an endpoint's cases file, without running it.
func (u *UI) evalInfo(name string) evalView {
	v := evalView{File: evals.Path(u.opts.ConfigPath, name)}
	cases, err := evals.Read(v.File)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		v.Error = err.Error()
	default:
		v.Cases = len(cases)
	}
	return v
}

// endpointEvals runs an endpoint's cases through the running gateway —
// logged, limited and charged as the signed-in user's UI key — and
// shows the results on the endpoint's page.
func (u *UI) endpointEvals(w http.ResponseWriter, r *http.Request, s *session) {
	e, ok := u.lookupEndpoint(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	v := u.evalInfo(e.Slug)
	if cases, err := evals.Read(v.File); err == nil {
		v.Ran = true
		path := u.opts.Snapshot().Config.Surfaces.AIGateway.Mount + "/" + e.Slug
		for _, c := range cases {
			row := evalRow{Name: c.Name}
			body, err := c.Body()
			if err != nil {
				row.Problems = []string{err.Error()}
				v.Results = append(v.Results, row)
				continue
			}
			out := u.call(r.Context(), s, path, body, callOpts{}, nil)
			row.Answer, row.Latency, row.Tokens = out.Answer+out.Error, millis(time.Duration(out.Latency*float64(time.Millisecond))),
				fmt.Sprintf("%s → %s", count(out.Input), count(out.Output))
			row.Problems = c.Expect.Check(evals.Outcome{Status: out.Status, Answer: out.Answer + out.Error,
				Latency: time.Duration(out.Latency * float64(time.Millisecond)), Output: out.Output})
			row.Pass = len(row.Problems) == 0
			if row.Pass {
				v.Passed++
			}
			v.Results = append(v.Results, row)
		}
		u.audit(r, s.user, "evals", fmt.Sprintf("%s: %d of %d passed", e.Slug, v.Passed, len(v.Results)))
	}
	p, err := u.endpointData(r, e)
	if err != nil {
		u.fail(w, "endpoint", err)
		return
	}
	p.Evals = v
	u.render(w, r, s, http.StatusOK, "endpoint", page{Title: e.Slug, Active: "endpoints", Data: p})
}
