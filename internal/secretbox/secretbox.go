// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package secretbox encrypts the secrets PromptGate stores itself —
// OAuth tokens — with AES-256-GCM. The key comes from
// PROMPTGATE_SECRET_KEY or from a key file PromptGate creates next to
// its config; the database alone reveals nothing.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EnvKey holds the key as base64 (32 bytes); it wins over the key file.
const EnvKey = "PROMPTGATE_SECRET_KEY"

// FileName is the key file next to the config.
const FileName = "secret.key"

const version = 1

// Errors from Open.
var (
	// ErrWrongKey: the value was sealed with another key (the key file
	// was replaced or PROMPTGATE_SECRET_KEY changed). Reconnecting
	// stores it anew.
	ErrWrongKey = errors.New("sealed with a different secret key")
	ErrCorrupt  = errors.New("sealed value is corrupt")
)

// Box seals and opens values. It is safe for concurrent use.
type Box struct {
	aead cipher.AEAD
	id   [4]byte // first bytes of SHA-256(key): tells a wrong key from corruption
}

// New returns a box for a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("secret key must be 32 bytes, got %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	b := &Box{aead: aead}
	sum := sha256.Sum256(key)
	copy(b.id[:], sum[:])
	return b, nil
}

// Load returns the box of PROMPTGATE_SECRET_KEY, or of the key file in
// dir, which it creates (0600) on first use.
func Load(dir string, getenv func(string) string) (*Box, error) {
	if v := strings.TrimSpace(getenv(EnvKey)); v != "" {
		key, err := decode(v)
		if err != nil {
			return nil, fmt.Errorf("%s: %w (create one with: openssl rand -base64 32)", EnvKey, err)
		}
		return New(key)
	}
	path := filepath.Join(dir, FileName)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return create(path)
	}
	if err != nil {
		return nil, err
	}
	key, err := decode(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return New(key)
}

func create(path string) (*Box, error) {
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// O_EXCL: two processes starting at once must not each write a key.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return waitFor(path)
	}
	if err != nil {
		return nil, err
	}
	_, err = f.WriteString(base64.StdEncoding.EncodeToString(key) + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	return New(key)
}

// waitFor reads a key file another process is writing right now.
func waitFor(path string) (*Box, error) {
	var err error
	for range 50 {
		var raw []byte
		if raw, err = os.ReadFile(path); err == nil {
			var key []byte
			if key, err = decode(strings.TrimSpace(string(raw))); err == nil {
				return New(key)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, fmt.Errorf("%s: %w", path, err)
}

func decode(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				return nil, fmt.Errorf("key must be 32 bytes, got %d", len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New("key is not base64")
}

// Seal encrypts plain; context binds the value to where it is stored
// (e.g. "oauth:github:access"), so a value copied to another row
// doesn't open.
func (b *Box) Seal(plain []byte, context string) []byte {
	out := make([]byte, 0, 1+len(b.id)+b.aead.NonceSize()+len(plain)+b.aead.Overhead())
	out = append(out, version)
	out = append(out, b.id[:]...)
	nonce := make([]byte, b.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out = append(out, nonce...)
	return b.aead.Seal(out, nonce, plain, []byte(context))
}

// Open decrypts what Seal returned for the same context.
func (b *Box) Open(sealed []byte, context string) ([]byte, error) {
	head := 1 + len(b.id) + b.aead.NonceSize()
	if len(sealed) < head+b.aead.Overhead() || sealed[0] != version {
		return nil, ErrCorrupt
	}
	if [4]byte(sealed[1:5]) != b.id {
		return nil, ErrWrongKey
	}
	plain, err := b.aead.Open(nil, sealed[5:head], sealed[head:], []byte(context))
	if err != nil {
		return nil, ErrCorrupt
	}
	return plain, nil
}
