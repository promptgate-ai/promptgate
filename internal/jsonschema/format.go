// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package jsonschema

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	uuidRE   = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	timeRE   = regexp.MustCompile(`^(\d{2}):(\d{2}):(\d{2})(\.\d+)?([zZ]|([+-])(\d{2}):(\d{2}))$`)
	schemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
)

// formats are the "format" values checked; any other is rejected at
// compile time rather than ignored.
var formats = map[string]func(string) bool{
	"date": isDate,
	"date-time": func(s string) bool {
		d, t, ok := strings.Cut(s, "T")
		if !ok {
			d, t, ok = strings.Cut(s, "t")
		}
		return ok && isDate(d) && isTime(t)
	},
	"time":  isTime,
	"email": isEmail,
	"uuid":  uuidRE.MatchString,
	"uri":   isURI,
	"ipv4": func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is4()
	},
	"ipv6": func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is6() && a.Zone() == ""
	},
}

func formatNames() string {
	names := make([]string, 0, len(formats))
	for k := range formats {
		names = append(names, k)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

func isDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil && len(s) == 10
}

// isTime checks an RFC 3339 full-time. A leap second (:60) is valid only
// where it can occur: at 23:59 UTC.
func isTime(s string) bool {
	m := timeRE.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	sec, _ := strconv.Atoi(m[3])
	var oh, om int
	if m[6] != "" {
		oh, _ = strconv.Atoi(m[7])
		om, _ = strconv.Atoi(m[8])
	}
	if h > 23 || mi > 59 || sec > 60 || oh > 23 || om > 59 {
		return false
	}
	if sec == 60 {
		utc := h*60 + mi
		switch m[6] {
		case "+":
			utc -= oh*60 + om
		case "-":
			utc += oh*60 + om
		}
		return (utc%1440+1440)%1440 == 23*60+59
	}
	return true
}

// isEmail checks an RFC 5321 mailbox: a dot-atom or quoted local part,
// and a host name or an address literal ([192.0.2.1], [IPv6:…]).
func isEmail(s string) bool {
	at := strings.LastIndexByte(s, '@')
	if at <= 0 || at == len(s)-1 {
		return false
	}
	local, domain := s[:at], s[at+1:]
	if !isQuoted(local) && !isDotAtom(local) {
		return false
	}
	if strings.HasPrefix(domain, "[") {
		lit, ok := strings.CutSuffix(domain[1:], "]")
		if !ok {
			return false
		}
		if len(lit) > 5 && strings.EqualFold(lit[:5], "IPv6:") {
			v6 := lit[5:]
			a, err := netip.ParseAddr(v6)
			return err == nil && a.Is6()
		}
		a, err := netip.ParseAddr(lit)
		return err == nil && a.Is4()
	}
	return isHostname(domain)
}

func isDotAtom(s string) bool {
	for _, atom := range strings.Split(s, ".") {
		if atom == "" {
			return false
		}
		for i := 0; i < len(atom); i++ {
			c := atom[i]
			if !(isAlnum(c) || strings.IndexByte("!#$%&'*+/=?^_`{|}~-", c) >= 0) {
				return false
			}
		}
	}
	return true
}

func isQuoted(s string) bool {
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return false
	}
	for i := 1; i < len(s)-1; i++ {
		c := s[i]
		switch {
		case c == '\\':
			i++
			if i >= len(s)-1 || s[i] < 32 || s[i] > 126 {
				return false
			}
		case c == '"' || c < 32 || c > 126:
			return false
		}
	}
	return true
}

// isHostname checks ASCII letter-digit-hyphen labels.
func isHostname(s string) bool {
	if len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			if !isAlnum(label[i]) && label[i] != '-' {
				return false
			}
		}
	}
	return true
}

// isURI checks an absolute RFC 3986 URI: a scheme, then only characters
// a URI may contain, with valid percent escapes; brackets only around
// an IP literal host.
func isURI(s string) bool {
	if !schemeRE.MatchString(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case isAlnum(c) || strings.IndexByte("-._~:/?#@!$&'()*+,;=", c) >= 0:
		case c == '%':
			if i+2 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) {
				return false
			}
			i += 2
		case c == '[' || c == ']': // checked with the authority below
		default:
			return false
		}
	}
	return validAuthority(s)
}

// validAuthority checks the //authority part, if any: an optional
// numeric port, and brackets only around an IP literal host.
func validAuthority(s string) bool {
	_, rest, ok := strings.Cut(s[strings.IndexByte(s, ':')+1:], "//")
	if !ok || !strings.HasPrefix(s[strings.IndexByte(s, ':')+1:], "//") {
		return !strings.ContainsAny(s, "[]")
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	auth := rest[:end]
	if strings.ContainsAny(rest[end:], "[]") {
		return false
	}
	if at := strings.LastIndexByte(auth, '@'); at >= 0 {
		if strings.ContainsAny(auth[:at], "[]") {
			return false
		}
		auth = auth[at+1:]
	}
	host, port := auth, ""
	if strings.HasPrefix(auth, "[") {
		i := strings.IndexByte(auth, ']')
		if i < 0 {
			return false
		}
		if _, err := netip.ParseAddr(auth[1:i]); err != nil {
			return false
		}
		host, port = "", strings.TrimPrefix(auth[i+1:], ":")
		if auth[i+1:] != "" && !strings.HasPrefix(auth[i+1:], ":") {
			return false
		}
	} else if i := strings.LastIndexByte(auth, ':'); i >= 0 {
		host, port = auth[:i], auth[i+1:]
	}
	if strings.ContainsAny(host, "[]") {
		return false
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func isHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
