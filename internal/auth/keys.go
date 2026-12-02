// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package auth classifies inbound credentials and verifies pg_ keys.
//
// pg_ keys are 256-bit random secrets. Because they carry full entropy, a
// plain SHA-256 digest is a safe at-rest form (no salt or slow hash is
// needed) and lets the hot path verify a key with one hash and one map
// lookup — no I/O, no allocation beyond the digest.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// KeyPrefix marks PromptGate keys.
const KeyPrefix = "pg_"

// Key is a verified pg_ key.
type Key struct {
	Name      string
	Providers []string // empty: every provider
	Endpoints []string // empty: every AI Gateway endpoint
	// Users is what the key does with user ids.
	Users config.UserPolicy
	// Control is what the key may do with PromptGate's own MCP tools.
	Control config.ControlLevel
	// MCP lists the MCP servers ("github") and single tools
	// ("github/get_issue") the key may use; empty: all of them.
	MCP []string
	// APIs lists the API Gateway APIs the key may call; empty: all.
	APIs []string
	// Access is what the key may do per "mcp:server", "mcp:server/tool",
	// "api:name" or "*"; nil is full everywhere.
	Access map[string]config.AccessLevel
	// Approve holds tool calls of this class and above for a person's yes.
	Approve config.AccessClass
}

// Level is the key's access level for the first of refs it names
// (most specific first), else its "*" level, else full.
func (k *Key) Level(refs ...string) config.AccessLevel {
	if len(k.Access) == 0 {
		return config.AccessFull
	}
	for _, r := range refs {
		if l, ok := k.Access[r]; ok && l != "" {
			return l
		}
	}
	if l, ok := k.Access["*"]; ok && l != "" {
		return l
	}
	return config.AccessFull
}

// ToolLevel is the key's access level for one tool of an MCP server.
func (k *Key) ToolLevel(server, tool string) config.AccessLevel {
	if len(k.Access) == 0 {
		return config.AccessFull
	}
	return k.Level("mcp:"+server+"/"+tool, "mcp:"+server)
}

// Allows reports whether the key may use the named provider.
func (k *Key) Allows(provider string) bool {
	return len(k.Providers) == 0 || slices.Contains(k.Providers, provider)
}

// AllowsEndpoint reports whether the key may call an AI Gateway endpoint.
func (k *Key) AllowsEndpoint(name string) bool {
	return len(k.Endpoints) == 0 || slices.Contains(k.Endpoints, name)
}

// AllowsAPI reports whether the key may call an API Gateway API.
func (k *Key) AllowsAPI(name string) bool {
	return len(k.APIs) == 0 || slices.Contains(k.APIs, name)
}

// AllowsMCPServer reports whether the key may use the whole server —
// its prompts and resources too, not only some of its tools.
func (k *Key) AllowsMCPServer(server string) bool {
	return len(k.MCP) == 0 || slices.Contains(k.MCP, server)
}

// AllowsMCPTool reports whether the key may call one tool of a server.
func (k *Key) AllowsMCPTool(server, tool string) bool {
	return k.AllowsMCPServer(server) || slices.Contains(k.MCP, server+"/"+tool)
}

// UsesMCPServer reports whether the key may use anything of a server.
func (k *Key) UsesMCPServer(server string) bool {
	if k.AllowsMCPServer(server) {
		return true
	}
	for _, e := range k.MCP {
		if strings.HasPrefix(e, server+"/") {
			return true
		}
	}
	return false
}

// KeyStore is an immutable in-memory index of active keys.
type KeyStore struct {
	byHash map[[sha256.Size]byte]*Key
}

// NewKeyStore indexes the configured keys; disabled keys are left out.
func NewKeyStore(keys []config.Key) (*KeyStore, error) {
	s := &KeyStore{byHash: make(map[[sha256.Size]byte]*Key, len(keys))}
	for _, k := range keys {
		if k.Disabled {
			continue
		}
		digest, err := parseHash(k.Hash)
		if err != nil {
			return nil, fmt.Errorf("key %q: %w", k.Name, err)
		}
		s.byHash[digest] = &Key{Name: k.Name, Providers: k.Providers, Endpoints: k.Endpoints, Users: k.Users, MCP: k.MCP, APIs: k.APIs, Control: k.Control, Access: k.Access, Approve: k.Approve}
	}
	return s, nil
}

// Len returns the number of active keys.
func (s *KeyStore) Len() int { return len(s.byHash) }

// Lookup verifies a plaintext pg_ key.
func (s *KeyStore) Lookup(plain string) (*Key, bool) {
	k, ok := s.byHash[sha256.Sum256([]byte(plain))]
	return k, ok
}

// Generate creates a new key and returns the plaintext (shown once) and
// its storable hash.
func Generate() (plain, hash string, err error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	plain = KeyPrefix + base64.RawURLEncoding.EncodeToString(b[:])
	return plain, Hash(plain), nil
}

// Hash returns the storable "sha256:<hex>" form of a key.
func Hash(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func parseHash(h string) ([sha256.Size]byte, error) {
	var out [sha256.Size]byte
	hexPart, ok := strings.CutPrefix(h, "sha256:")
	if !ok {
		return out, fmt.Errorf("unsupported hash %q", h)
	}
	n, err := hex.Decode(out[:], []byte(hexPart))
	if err != nil || n != sha256.Size {
		return out, fmt.Errorf("malformed hash")
	}
	return out, nil
}
