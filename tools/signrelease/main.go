// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command signrelease manages the Ed25519 release signing key:
//
//	signrelease keygen -pub internal/update/release.pub -priv <file outside the repo>
//	signrelease sign   -in dist/checksums.txt -out dist/checksums.txt.sig   (key: $PROMPTGATE_SIGNING_KEY)
//	signrelease verify -in dist/checksums.txt -sig dist/checksums.txt.sig -pub internal/update/release.pub
//
// The private key lives only in the CI secret PROMPTGATE_SIGNING_KEY (and
// an offline backup); the public key is compiled into every binary.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/update"
)

// EnvKey holds the base64 private key during signing.
const EnvKey = "PROMPTGATE_SIGNING_KEY"

func run(args []string, getenv func(string) string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: signrelease keygen|sign|verify [flags]")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	pubPath := fs.String("pub", "", "public key file (base64)")
	privPath := fs.String("priv", "", "private key file to create (keygen)")
	in := fs.String("in", "", "file to sign or verify")
	out := fs.String("out", "", "signature output (sign)")
	sigPath := fs.String("sig", "", "signature file (verify)")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	switch args[0] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		if err := os.WriteFile(*privPath, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
			return err
		}
		return os.WriteFile(*pubPath, []byte(base64.StdEncoding.EncodeToString(pub)+"\n"), 0o644)
	case "sign":
		raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(getenv(EnvKey)))
		if err != nil || len(raw) != ed25519.PrivateKeySize {
			return fmt.Errorf("$%s must hold a base64 Ed25519 private key", EnvKey)
		}
		data, err := os.ReadFile(*in)
		if err != nil {
			return err
		}
		sig := ed25519.Sign(ed25519.PrivateKey(raw), data)
		return os.WriteFile(*out, []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644)
	case "verify":
		pubRaw, err := os.ReadFile(*pubPath)
		if err != nil {
			return err
		}
		pub, err := update.ParsePublicKey(string(pubRaw))
		if err != nil {
			return err
		}
		data, err := os.ReadFile(*in)
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(*sigPath)
		if err != nil {
			return err
		}
		if err := update.VerifySignature(pub, data, sig); err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, "signature OK")
		return err
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "signrelease:", err)
		os.Exit(1)
	}
}
