// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import "strings"

// card matches card numbers, bare or grouped by spaces or dashes, of a
// length their issuer uses (cardLength), passing the Luhn check.
func (t *numToken) card(text string, validate bool) int {
	if s := t.g[0].start; t.plus || t.g[0].paren || s >= 2 && text[s-1] == ' ' && isDigit(text[s-2]) {
		return 0 // a card starts a number, never follows "1234 "
	}
	prefix := text[t.g[0].start:min(t.g[0].start+4, t.g[0].end)]
	for k := t.n; k >= 1; k-- {
		if !cardLength(prefix, t.digits(k)) || !t.seps(k, " -") || !t.ends(text, k) {
			continue
		}
		short := false
		for _, g := range t.g[:k] {
			short = short || k > 1 && g.end-g.start < 3
		}
		if !short && (!validate || t.luhn(text, k)) {
			return k
		}
	}
	return 0
}

// cardLength reports whether d digits starting with prefix (up to four
// digits) can be a card: 13–19 for the major networks (2–6), 12 for
// Maestro, 15 for UATP (1), 15–19 for JCB's 1800 and 14–19 for
// UnionPay's 81. Other numbers starting with 1 — millisecond
// timestamps — are left alone.
func cardLength(prefix string, d int) bool {
	switch c := prefix[0]; {
	case strings.HasPrefix(prefix, "1800"):
		return d >= 15 && d <= 19
	case c == '1':
		return d == 15
	case strings.HasPrefix(prefix, "81"):
		return d >= 14 && d <= 19
	case c >= '2' && c <= '6':
		return d >= 13 && d <= 19 || d == 12 && (c == '5' || c == '6' || prefix == "4936")
	}
	return false
}

func (t *numToken) luhn(text string, k int) bool {
	sum, double := 0, false
	for gi := k - 1; gi >= 0; gi-- {
		for i := t.g[gi].end - 1; i >= t.g[gi].start; i-- {
			d := int(text[i] - '0')
			if double {
				if d *= 2; d > 9 {
					d -= 9
				}
			}
			sum += d
			double = !double
		}
	}
	return sum%10 == 0
}
