// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package update

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// Errors that abort an update before anything is replaced.
var (
	ErrBadSignature = errors.New("update: checksums signature is invalid — refusing to install")
	ErrBadChecksum  = errors.New("update: download does not match its signed checksum — refusing to install")
)

// ParsePublicKey decodes a base64 Ed25519 public key.
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("update: malformed public key")
	}
	return ed25519.PublicKey(raw), nil
}

// VerifySignature checks the base64 Ed25519 signature over checksums.txt.
func VerifySignature(pub ed25519.PublicKey, checksums, sigB64 []byte) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, checksums, sig) {
		return ErrBadSignature
	}
	return nil
}

// ParseChecksums reads `sha256sum` output: "<hex>  <file>" per line.
func ParseChecksums(data []byte) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, "  ")
		if !ok || len(sum) != 64 {
			return nil, fmt.Errorf("update: malformed checksums line %q", line)
		}
		out[strings.TrimPrefix(name, "*")] = strings.ToLower(sum)
	}
	return out, sc.Err()
}

// VerifyChecksum compares data against the expected hex SHA-256.
func VerifyChecksum(data []byte, wantHex string) error {
	want, err := hex.DecodeString(wantHex)
	if err != nil {
		return ErrBadChecksum
	}
	got := sha256.Sum256(data)
	if subtle.ConstantTimeCompare(got[:], want) != 1 {
		return ErrBadChecksum
	}
	return nil
}
