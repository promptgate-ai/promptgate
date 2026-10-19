// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package builtin

import (
	"net/netip"
	"strings"
)

// emails finds addresses from each '@': the local part backwards, the
// domain forwards, which needs a dot and a top-level domain of two or
// more letters. Credentials in URLs (postgres://user:pw@host) are the
// secret scanner's business, not addresses.
func (p *pii) emails(text string, add func(string, int, int)) {
	for i := 0; ; {
		at := strings.IndexByte(text[i:], '@')
		if at < 0 {
			return
		}
		at += i
		i = at + 1
		s := at
		for s > 0 && isLocalByte(text[s-1]) {
			s--
		}
		for s < at && text[s] == '.' {
			s++
		}
		if s == at || inURL(text, s) {
			continue
		}
		if e := domainEnd(text, at+1); e > 0 {
			add(kindEmail, s, e)
			i = e
		}
	}
}

func isLocalByte(c byte) bool {
	return isWordByte(c) || c == '.' || c == '%' || c == '+' || c == '-'
}

// domainEnd returns the end of a domain starting at text[i], or -1.
func domainEnd(text string, i int) int {
	e := i
	for e < len(text) && (isWordByte(text[e]) && text[e] != '_' || text[e] == '.' || text[e] == '-') {
		e++
	}
	for e > i && (text[e-1] == '.' || text[e-1] == '-') {
		e--
	}
	d := text[i:e]
	dot := strings.LastIndexByte(d, '.')
	if dot <= 0 || strings.Contains(d, "..") || len(d)-dot-1 < 2 {
		return -1
	}
	for _, c := range []byte(d[dot+1:]) {
		if !isLetter(c) {
			return -1
		}
	}
	return e
}

// inURL reports whether text[s] is inside a URL: "://" occurs earlier
// in the same run of non-space bytes.
func inURL(text string, s int) bool {
	lo := max(0, s-256)
	run := text[lo:s]
	if sp := strings.LastIndexAny(run, " \t\r\n\"'<>"); sp >= 0 {
		run = run[sp+1:]
	}
	return strings.Contains(run, "://")
}

// ipv6s finds IPv6 addresses from each ':' — runs of hex digits, colons
// and dots (for ::ffff:1.2.3.4) that net/netip accepts. A digit is
// required, so code like a::b or dead::beef isn't taken for one.
func ipv6s(text string, add func(string, int, int)) {
	for i := 0; ; {
		c := strings.IndexByte(text[i:], ':')
		if c < 0 {
			return
		}
		c += i
		s, e := c, c+1
		for s > 0 && isIPv6Byte(text[s-1]) {
			s--
		}
		for e < len(text) && isIPv6Byte(text[e]) {
			e++
		}
		i = e
		for e > c+1 && text[e-1] == '.' {
			e--
		}
		if s > 0 && isWordByte(text[s-1]) || e < len(text) && isWordByte(text[e]) ||
			strings.Count(text[s:e], ":") < 2 || strings.IndexAny(text[s:e], "0123456789") < 0 {
			continue
		}
		if a, err := netip.ParseAddr(text[s:e]); err == nil && a.Is6() && !a.IsUnspecified() && !a.IsLoopback() {
			add(kindIP, s, e)
		}
	}
}

func isIPv6Byte(c byte) bool {
	return isDigit(c) || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F' || c == ':' || c == '.'
}

// iban matches an IBAN at text[i] — country code, check digits and the
// country's exact length, optionally in groups split by single spaces —
// and checks it with mod-97.
func (p *pii) iban(text string, i int, add func(string, int, int)) int {
	if i+4 > len(text) || !isLetter(text[i+1]) || !isDigit(text[i+2]) || !isDigit(text[i+3]) {
		return -1
	}
	n := ibanLengths[strings.ToUpper(text[i:i+2])]
	if n == 0 {
		return -1
	}
	var buf [34]byte
	copy(buf[:4], text[i:i+4])
	got, e := 4, i+4
	for got < n && e < len(text) {
		c := text[e]
		switch {
		case isDigit(c) || isLetter(c):
			buf[got] = c
			got++
		case c == ' ' && e+1 < len(text) && (isDigit(text[e+1]) || isLetter(text[e+1])):
		default:
			return -1
		}
		e++
	}
	if got < n || e < len(text) && isWordByte(text[e]) {
		return -1
	}
	if p.validate && !mod97(buf[:n]) {
		return e // a mistyped IBAN; its digits aren't a phone number
	}
	add(kindIBAN, i, e)
	return e
}

// mod97 is the IBAN check: the country code and check digits move to
// the end, letters become 10–35, and the number mod 97 must be 1.
func mod97(iban []byte) bool {
	r := 0
	for k := range iban {
		c := iban[(k+4)%len(iban)]
		switch {
		case isDigit(c):
			r = (r*10 + int(c-'0')) % 97
		default:
			v := int(c|0x20-'a') + 10
			r = (r*100 + v) % 97
		}
	}
	return r == 1
}

// ibanLengths is the SWIFT IBAN registry: country → total length.
var ibanLengths = map[string]int{
	"AD": 24, "AE": 23, "AL": 28, "AT": 20, "AZ": 28, "BA": 20, "BE": 16, "BG": 22,
	"BH": 22, "BI": 27, "BR": 29, "BY": 28, "CH": 21, "CR": 22, "CY": 28, "CZ": 24,
	"DE": 22, "DJ": 27, "DK": 18, "DO": 28, "EE": 20, "EG": 29, "ES": 24, "FI": 18,
	"FK": 18, "FO": 18, "FR": 27, "GB": 22, "GE": 22, "GI": 23, "GL": 18, "GR": 27,
	"GT": 28, "HR": 21, "HU": 28, "IE": 22, "IL": 23, "IQ": 23, "IS": 26, "IT": 27,
	"JO": 30, "KW": 30, "KZ": 20, "LB": 28, "LC": 32, "LI": 21, "LT": 20, "LU": 20,
	"LV": 21, "LY": 25, "MC": 27, "MD": 24, "ME": 22, "MK": 19, "MN": 20, "MR": 27,
	"MT": 31, "MU": 30, "NI": 28, "NL": 18, "NO": 15, "OM": 23, "PK": 24, "PL": 28,
	"PS": 29, "PT": 25, "QA": 29, "RO": 24, "RS": 22, "RU": 33, "SA": 24, "SC": 31,
	"SD": 18, "SE": 24, "SI": 19, "SK": 24, "SM": 27, "SO": 23, "ST": 25, "SV": 28,
	"TL": 23, "TN": 24, "TR": 26, "UA": 29, "VA": 22, "VG": 24, "XK": 20, "YE": 30,
}
