// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package agentproxy

import (
	"net/http"

	"github.com/promptgate-ai/promptgate/internal/jsonsniff"
)

// identify names the end user the request is for, from the header or
// the body fields readBody already located. A missing id on a key that
// requires one, or a malformed header, is the client's error: 400.
func identify(_ *Handler, x *exchange) *rejection {
	users := x.snap.Users
	if !users.Enabled() {
		return nil
	}
	fields := (*[3]jsonsniff.Field)(x.fields[2:])
	u, err := users.FromFields(x.r.Header, x.body, fields, users.Policy(x.dec.Managed))
	if err != nil {
		return reject(http.StatusBadRequest, err.Error())
	}
	x.user, x.ev.User = u, users.Logged(u)
	return nil
}
