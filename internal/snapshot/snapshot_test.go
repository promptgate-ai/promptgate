// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package snapshot

import (
	"testing"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/provider/catalog"
)

func TestBuild(t *testing.T) {
	cfg := config.Default()
	cfg.Keys = []config.Key{{Name: "k", Hash: auth.Hash("pg_x")}}
	s, err := Build(cfg, catalog.Builtin(), func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if s.Providers.Default.Name != "openai" || s.Keys.Len() != 1 || s.Config != cfg || s.Pricing.Len() == 0 {
		t.Fatalf("snapshot = %+v", s)
	}
	cfg.DefaultProvider = "nope"
	if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil {
		t.Error("unknown provider must fail")
	}
	cfg.DefaultProvider = "openai"
	cfg.Keys = []config.Key{{Name: "bad", Hash: "md5:x"}}
	if _, err := Build(cfg, catalog.Builtin(), func(string) string { return "" }); err == nil {
		t.Error("bad key hash must fail")
	}
}
