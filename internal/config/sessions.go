// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"errors"
	"time"
)

// DefaultMaxSessions bounds the sessions held in memory.
const DefaultMaxSessions = 10000

// Sessions configures the session store shared by all endpoints.
type Sessions struct {
	// Max is how many sessions are kept; the least recently used goes
	// first beyond that.
	Max int `yaml:"max"`
}

// EndpointSessions turns on conversation history for one endpoint.
type EndpointSessions struct {
	// TTL is how long an unused session lives (default 1h).
	TTL Duration `yaml:"ttl,omitempty" json:"ttl,omitempty"`
	// MaxMessages and MaxTokens (characters / 4) bound the history.
	MaxMessages int `yaml:"max_messages,omitempty" json:"max_messages,omitempty"`
	MaxTokens   int `yaml:"max_tokens,omitempty" json:"max_tokens,omitempty"`
	// Overflow is what happens beyond the bounds: trim (default) drops
	// the oldest turns, reject refuses the request with 409.
	Overflow string `yaml:"overflow,omitempty" json:"overflow,omitempty"`
}

// DefaultSessionTTL is how long an unused session lives by default.
const DefaultSessionTTL = Duration(time.Hour)

// TTLOrDefault returns the TTL, or the default when unset.
func (s *EndpointSessions) TTLOrDefault() time.Duration {
	if s.TTL == 0 {
		return DefaultSessionTTL.Std()
	}
	return s.TTL.Std()
}

func (s *EndpointSessions) validate() error {
	switch {
	case s.TTL < 0 || s.MaxMessages < 0 || s.MaxTokens < 0:
		return errors.New("sessions: ttl, max_messages and max_tokens must not be negative")
	case s.Overflow != "" && s.Overflow != "trim" && s.Overflow != "reject":
		return errors.New("sessions.overflow: must be trim or reject")
	}
	return nil
}
