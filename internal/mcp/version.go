// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package mcp

import "slices"

// Protocol versions PromptGate speaks.
const (
	Version20260728 = "2026-07-28" // modern: stateless, per-request _meta
	Version20251125 = "2025-11-25" // legacy: initialize + Mcp-Session-Id
	Version20250618 = "2025-06-18"
	Version20250326 = "2025-03-26" // first Streamable HTTP; JSON-RPC batches

	// firstModern is the first version without the initialize handshake.
	firstModern = Version20260728
)

// LatestModern and LatestLegacy are what PromptGate asks for first.
const (
	LatestModern = Version20260728
	LatestLegacy = Version20251125
)

var (
	modernVersions = []string{Version20260728}
	legacyVersions = []string{Version20251125, Version20250618, Version20250326}
)

// Era tells the two protocol generations apart.
type Era uint8

// Eras.
const (
	EraUnknown Era = iota
	EraLegacy      // initialize handshake, sessions (≤ 2025-11-25)
	EraModern      // per-request metadata (≥ 2026-07-28)
)

func (e Era) String() string {
	switch e {
	case EraLegacy:
		return "legacy"
	case EraModern:
		return "modern"
	}
	return "unknown"
}

// IsModern reports whether v belongs to the modern era. Versions are
// dates, so later ones — even unknown — compare as strings.
func IsModern(v string) bool { return v >= firstModern }

// EraOf is the era of version v.
func EraOf(v string) Era {
	if IsModern(v) {
		return EraModern
	}
	return EraLegacy
}

// Supported reports whether PromptGate speaks version v.
func Supported(v string) bool {
	return slices.Contains(modernVersions, v) || slices.Contains(legacyVersions, v)
}

// ModernVersions lists the modern versions, newest first — what an
// UnsupportedProtocolVersion error on a per-request call advertises.
func ModernVersions() []string { return slices.Clone(modernVersions) }

// LegacyVersions lists the legacy versions, newest first.
func LegacyVersions() []string { return slices.Clone(legacyVersions) }

// NegotiateLegacy answers an initialize request for version requested:
// the same version when PromptGate speaks it, else its latest legacy
// version, as the legacy lifecycle prescribes.
func NegotiateLegacy(requested string) string {
	if slices.Contains(legacyVersions, requested) {
		return requested
	}
	return LatestLegacy
}

// PickModern chooses the newest version both sides speak from a peer's
// supported list; ok is false when there is none.
func PickModern(peer []string) (string, bool) {
	for _, v := range modernVersions {
		if slices.Contains(peer, v) {
			return v, true
		}
	}
	return "", false
}

// AllowsBatch reports whether a legacy session in version v may send
// JSON-RPC batches (only 2025-03-26 did).
func AllowsBatch(v string) bool { return v == Version20250326 }
