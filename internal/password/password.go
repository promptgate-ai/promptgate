// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Package password hashes and checks web UI passwords with PBKDF2-SHA256
// from the standard library — no third-party crypto.
package password

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Iterations follows the OWASP recommendation for PBKDF2-HMAC-SHA256.
const Iterations = 600_000

// Length limits for new passwords.
const (
	MinLength = 12
	MaxLength = 256
)

const (
	prefix  = "pbkdf2-sha256"
	saltLen = 16
	keyLen  = 32
)

var b64 = base64.RawStdEncoding

// Hash returns "pbkdf2-sha256$<iterations>$<salt>$<key>" for pw.
func Hash(pw string) (string, error) {
	return HashWith(pw, Iterations)
}

// HashWith hashes with another iteration count; Verify reads the count
// from the hash. Tests use it to keep sign-ins fast.
func HashWith(pw string, iter int) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, pw, salt, iter, keyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s$%d$%s$%s", prefix, iter, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify reports whether pw matches an encoded hash, in constant time.
func Verify(encoded, pw string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != prefix {
		return false, errors.New("password: unknown hash format")
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false, errors.New("password: bad iteration count")
	}
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false, errors.New("password: bad encoding")
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iter, len(want))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummy is verified against when a user doesn't exist, so a login takes
// as long for an unknown name as for a wrong password. It is made on
// first use: every other command would pay for it at start.
var dummy = sync.OnceValue(func() string {
	h, _ := Hash("promptgate-unknown-user")
	return h
})

// Burn spends the time of one Verify.
func Burn(pw string) { _, _ = Verify(dummy(), pw) }

// Check enforces the rules for a new password.
func Check(pw string) error {
	n := utf8.RuneCountInString(pw)
	switch {
	case n < MinLength:
		return fmt.Errorf("the password needs at least %d characters", MinLength)
	case n > MaxLength:
		return fmt.Errorf("the password may have at most %d characters", MaxLength)
	case strings.TrimSpace(pw) != pw:
		return errors.New("the password may not start or end with spaces")
	}
	return nil
}

const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"

// Random returns a password of n characters from an alphabet without
// look-alikes (0/O, 1/l/I).
func Random(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[randIndex(len(alphabet))]
	}
	return string(b)
}

// randIndex draws uniformly from [0, n) by rejection sampling.
func randIndex(n int) int {
	limit := 256 - 256%n
	var one [1]byte
	for {
		if _, err := rand.Read(one[:]); err != nil {
			panic(err) // crypto/rand never fails on supported platforms
		}
		if int(one[0]) < limit {
			return int(one[0]) % n
		}
	}
}
