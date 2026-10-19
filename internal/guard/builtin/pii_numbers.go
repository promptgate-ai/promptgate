// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import "strings"

// numToken is a run of digit groups such as "+49 (0) 30 1234567",
// "4111-1111-1111-1111" or "10.0.0.1", parsed once and then judged by
// each number kind on a prefix of its groups.
type numToken struct {
	plus bool // starts with '+'
	g    [maxGroups]group
	n    int
}

// group is one run of digits; sep is the byte before it (0 for the
// first, ')' when it directly follows a closing parenthesis).
type group struct {
	start, end int // the digits
	stop       int // after the group, past a closing parenthesis
	sep        byte
	paren      bool
}

const maxGroups = 8

func parseNumber(text string, i int) (t numToken) {
	j := i
	if text[j] == '+' {
		t.plus = true
		j++
	}
	var sep byte
	for t.n < maxGroups {
		paren := j < len(text) && text[j] == '('
		s := j
		if paren {
			s++
		}
		e := s
		for e < len(text) && isDigit(text[e]) {
			e++
		}
		stop := e
		if paren {
			if e == s || e >= len(text) || text[e] != ')' {
				return t
			}
			stop = e + 1
		}
		if e == s {
			return t
		}
		t.g[t.n] = group{start: s, end: e, stop: stop, sep: sep, paren: paren}
		t.n++
		j = stop
		if j >= len(text) {
			return t
		}
		switch c := text[j]; {
		case strings.IndexByte(" -./", c) >= 0 && j+1 < len(text) && (isDigit(text[j+1]) || text[j+1] == '('):
			sep = c
			j++
		case paren && isDigit(c):
			sep = ')'
		default:
			return t
		}
	}
	return t
}

// digits counts the digits of the first k groups.
func (t *numToken) digits(k int) int {
	n := 0
	for _, g := range t.g[:k] {
		n += g.end - g.start
	}
	return n
}

// ends reports whether a match of the first k groups stands on its
// own: the token ends there, or continues only after a space.
func (t *numToken) ends(text string, k int) bool {
	if k < t.n {
		return t.g[k].sep == ' '
	}
	stop := t.g[k-1].stop
	return stop >= len(text) || !isWordByte(text[stop])
}

// seps reports whether groups 1..k-1 are all separated by one byte out
// of allowed, the same byte throughout.
func (t *numToken) seps(k int, allowed string) bool {
	for _, g := range t.g[1:k] {
		if g.sep != t.g[1].sep || strings.IndexByte(allowed, g.sep) < 0 || g.paren {
			return false
		}
	}
	return true
}

func (t *numToken) lens(want ...int) bool {
	if len(want) > t.n {
		return false
	}
	for i, w := range want {
		if t.g[i].end-t.g[i].start != w {
			return false
		}
	}
	return true
}

// number tries the number kinds on the token at text[i] and returns
// the end of a match, or -1.
func (p *pii) number(text string, i int, add func(string, int, int)) int {
	t := parseNumber(text, i)
	if t.n == 0 {
		return -1
	}
	try := func(kind string, k int) int {
		if k == 0 {
			return -1
		}
		end := t.g[k-1].stop
		add(kind, i, end)
		return end
	}
	if p.on.ip {
		switch k := t.ipv4(text); {
		case k > 0:
			return try(kindIP, k)
		case k < 0: // an address, just not personal
			return t.g[-k-1].stop
		}
	}
	if p.on.ssn {
		if end := try(kindSSN, t.ssn(text, p.validate)); end > 0 {
			return end
		}
	}
	if p.on.card {
		if end := try(kindCard, t.card(text, p.validate)); end > 0 {
			return end
		}
	}
	if p.on.phone {
		return try(kindPhone, t.phone(text))
	}
	return -1
}

// ipv4 matches four dotted octets; a CIDR suffix or port may follow.
// It returns the number of groups, negated for addresses to skip.
func (t *numToken) ipv4(text string) int {
	if t.plus || t.n < 4 || t.g[0].paren || !t.seps(4, ".") {
		return 0
	}
	if t.n > 4 && t.g[4].sep != ' ' && t.g[4].sep != '/' {
		return 0
	}
	if t.n == 4 && !t.ends(text, 4) {
		return 0
	}
	var b [4]byte
	for i, g := range t.g[:4] {
		v := atoi(text[g.start:g.end])
		if g.end-g.start > 3 || v > 255 {
			return 0
		}
		b[i] = byte(v)
	}
	// Loopback and 0.0.0.0 fill configs and code but say nothing about
	// anyone; four numbers near "version" are one (6.8.0.0).
	if b[0] == 127 || b == [4]byte{} || nearWord(text, t.g[0].start, t.g[3].end, "version") {
		return -4
	}
	return 4
}

// ssn matches 123-45-6789 (or spaced), and nine bare digits when the
// words "ssn" or "social" are close by.
func (t *numToken) ssn(text string, validate bool) int {
	if t.plus || t.g[0].paren {
		return 0
	}
	g := t.g
	switch {
	case t.lens(3, 2, 4) && t.seps(3, "- ") && t.ends(text, 3):
		if !validate || validSSN(text[g[0].start:g[0].end], text[g[1].start:g[1].end], text[g[2].start:g[2].end]) {
			return 3
		}
	case t.lens(9) && t.ends(text, 1) && nearWord(text, g[0].start, g[0].end, "ssn", "social"):
		s := text[g[0].start:g[0].end]
		if !validate || validSSN(s[:3], s[3:5], s[5:]) {
			return 1
		}
	}
	return 0
}

// validSSN rejects numbers the SSA never issues: area 000, 666 or
// 900–999, group 00, serial 0000.
func validSSN(area, grp, serial string) bool {
	a := atoi(area)
	return a != 0 && a != 666 && a < 900 && grp != "00" && serial != "0000"
}

// phone matches international numbers (+49 30 1234567, 0049…), US
// formats ((555) 123-4567, 555-123-4567, 1-555-123-4567) and national
// numbers with a trunk 0 (030 1234567, 0171/1234567). Bare digit runs
// without a + or 00 are too ambiguous and never match.
func (t *numToken) phone(text string) int {
	first := text[t.g[0].start:t.g[0].end]
	for k := t.n; k >= 1; k-- {
		if !t.ends(text, k) {
			continue
		}
		d := t.digits(k)
		switch {
		case t.plus || strings.HasPrefix(first, "00") && !t.g[0].paren:
			lo := 10 // 00 counts as digits
			if t.plus {
				lo = 8
			}
			if d >= lo && d <= 15 {
				return k
			}
		case t.g[0].paren:
			if k >= 2 && d >= 9 && d <= 12 && t.parenSeps(k) {
				return k
			}
		case k == 3 && t.lens(3, 3, 4) && t.seps(3, "-. "),
			k == 4 && first == "1" && t.lens(1, 3, 3, 4) && t.seps(4, "-. "):
			return k
		case first[0] == '0' && len(first) >= 2 && len(first) <= 5 && k >= 2 && k <= 4 &&
			d >= 9 && d <= 12 && t.seps(k, "-/ ."):
			return k
		}
	}
	return 0
}

// parenSeps accepts "(555) 123-4567" and "(030)1234567": after the
// parenthesis any one separator, then the same one throughout.
func (t *numToken) parenSeps(k int) bool {
	for _, g := range t.g[1:k] {
		if g.paren || strings.IndexByte(" -.)", g.sep) < 0 {
			return false
		}
	}
	return true
}

// nearWord reports whether one of words (lower case) occurs within 40
// bytes of text[start:end], ignoring case.
func nearWord(text string, start, end int, words ...string) bool {
	win := text[max(0, start-40):min(len(text), end+40)]
	for _, w := range words {
		for i := 0; i+len(w) <= len(win); i++ {
			if strings.EqualFold(win[i:i+len(w)], w) {
				return true
			}
		}
	}
	return false
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}
