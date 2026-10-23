// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Rate is "N per period", written "60/m", "10/s", "1000/h", "5000/d" or
// with any duration as the period ("100/10s").
type Rate struct {
	N   int64
	Per time.Duration
}

var rateUnits = map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}

// ParseRate parses the formats accepted by Rate.
func ParseRate(s string) (Rate, error) {
	num, per, ok := strings.Cut(strings.TrimSpace(s), "/")
	n, err := strconv.ParseInt(strings.TrimSpace(num), 10, 64)
	if !ok || err != nil || n <= 0 {
		return Rate{}, fmt.Errorf("invalid rate %q (want N/unit, e.g. 60/m)", s)
	}
	per = strings.TrimSpace(per)
	d, known := rateUnits[per]
	if !known {
		parsed, err := ParseDuration(per)
		if err != nil || parsed <= 0 {
			return Rate{}, fmt.Errorf("invalid rate %q: period must be s, m, h, d or a duration", s)
		}
		d = parsed.Std()
	}
	return Rate{N: n, Per: d}, nil
}

// PerSecond is the refill speed of a token bucket enforcing r.
func (r Rate) PerSecond() float64 { return float64(r.N) / r.Per.Seconds() }

// String renders the rate in the notation ParseRate reads.
func (r Rate) String() string {
	for _, u := range []string{"d", "h", "m", "s"} {
		if r.Per == rateUnits[u] {
			return strconv.FormatInt(r.N, 10) + "/" + u
		}
	}
	return strconv.FormatInt(r.N, 10) + "/" + Duration(r.Per).String()
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (r *Rate) UnmarshalYAML(n *yaml.Node) error {
	parsed, err := ParseRate(n.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", n.Line, err)
	}
	*r = parsed
	return nil
}

// MarshalYAML implements yaml.Marshaler.
func (r Rate) MarshalYAML() (any, error) { return r.String(), nil }

// Limit is a request rate limit. YAML accepts the short form "60/m" or
// {requests: 60/m, burst: 10}.
type Limit struct {
	Requests Rate `yaml:"requests"`
	// Burst is how many requests may arrive at once; 0 means Requests.N.
	Burst int64 `yaml:"burst"`
}

// UnmarshalYAML implements yaml.Unmarshaler. The mapping form is decoded
// by hand because Node.Decode would drop the strict known-fields check.
func (l *Limit) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		return l.Requests.UnmarshalYAML(n)
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: limit must be \"N/unit\" or {requests, burst}", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "requests":
			if err := l.Requests.UnmarshalYAML(v); err != nil {
				return err
			}
		case "burst":
			b, err := strconv.ParseInt(v.Value, 10, 64)
			if err != nil {
				return fmt.Errorf("line %d: burst must be a whole number", v.Line)
			}
			l.Burst = b
		default:
			return fmt.Errorf("line %d: field %s not found in limit", k.Line, k.Value)
		}
	}
	return nil
}

// Capacity is the bucket size: Burst, or Requests.N when unset.
func (l Limit) Capacity() int64 {
	if l.Burst > 0 {
		return l.Burst
	}
	return l.Requests.N
}

// Limits caps request rates. Each map is keyed by name — a pg_ key, a
// model alias or a provider — and "*" applies to every name in the scope
// that has no entry of its own (each still gets its own bucket).
type Limits struct {
	Keys      map[string]Limit `yaml:"keys"`
	Models    map[string]Limit `yaml:"models"`
	Providers map[string]Limit `yaml:"providers"`
	// Users limits each end user, counted per key and user.
	Users map[string]Limit `yaml:"users"`
	// Endpoints limits each AI Gateway endpoint.
	Endpoints map[string]Limit `yaml:"endpoints"`
	// MCP limits calls per MCP server ("files") or tool ("github/create_issue").
	MCP map[string]Limit `yaml:"mcp"`
	// APIs limits calls per API Gateway API, shared by all keys.
	APIs map[string]Limit `yaml:"apis"`
}

// AnyLimit is the "every name" entry of a scope.
const AnyLimit = "*"

func (ls Limits) validate() []error {
	var errs []error
	for _, s := range []struct {
		name string
		m    map[string]Limit
	}{{"keys", ls.Keys}, {"models", ls.Models}, {"providers", ls.Providers}, {"users", ls.Users}, {"endpoints", ls.Endpoints}, {"mcp", ls.MCP}, {"apis", ls.APIs}} {
		for _, name := range sortedKeys(s.m) {
			l := s.m[name]
			if s.name == "users" && name != AnyLimit && !ValidUserID(name, maxUserMaxLength) {
				errs = append(errs, fmt.Errorf("limits.users.%s: not a valid user id", name))
			}
			if l.Requests.N <= 0 {
				errs = append(errs, fmt.Errorf("limits.%s.%s: requests is required (e.g. 60/m)", s.name, name))
			}
			if l.Burst < 0 {
				errs = append(errs, fmt.Errorf("limits.%s.%s: burst must not be negative", s.name, name))
			}
		}
	}
	return errs
}
