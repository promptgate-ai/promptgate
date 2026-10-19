// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package guard

import (
	"strings"
	"testing"

	"github.com/promptgate-ai/promptgate/internal/config"
)

func TestRedact(t *testing.T) {
	s := mustBuild(t, config.GuardRules{"t_email": {"action": "redact"}, "t_user": {}})
	res, err := s.Inspect([]byte(`{"messages":[{"role":"user","content":"a@b.c, a@b.c"},{"role":"tool","content":"x a@b.c"}]}`), &Request{})
	if err != nil || !res.Rewritten || res.Vault == nil {
		t.Fatalf("%+v %v", res, err)
	}
	if string(res.Body) != `{"messages":[{"role":"user","content":"[[EMAIL_001]], [[EMAIL_001]]"},{"role":"tool","content":"x [[EMAIL_001]]"}]}` {
		t.Errorf("body %s", res.Body)
	}
	if res.Summary() != "t_email: redacted email×3" || len(res.Vault.Pairs()) != 1 || res.Vault.Pairs()[0].Value != "a@b.c" {
		t.Errorf("%s %v", res.Summary(), res.Vault.Pairs())
	}
	// Only guards that can mask can redact.
	if _, err := Build(config.GuardRules{"t_user": {"action": "redact"}}); err == nil || !strings.Contains(err.Error(), "is not one of log, block") {
		t.Errorf("t_user: %v", err)
	}
	if _, err := Build(config.GuardRules{"t_at": {"action": "x"}}); err == nil || !strings.Contains(err.Error(), "block, mask, log, redact") {
		t.Errorf("t_at: %v", err)
	}
}

func TestVaultTokens(t *testing.T) {
	var v *Vault
	if v.Pairs() != nil {
		t.Error("nil vault")
	}
	v = &Vault{}
	a, b, c := v.Token("email", "a@b.io"), v.Token("email", "c@d.io"), v.Token("employee-id", "a@b.io")
	if a != "[[EMAIL_001]]" || b != "[[EMAIL_002]]" || c != a || v.Token("", "x") != "[[REDACTED_001]]" ||
		v.Token("my-Id9", "y") != "[[MY_ID9_001]]" || len(v.Pairs()) != 4 {
		t.Errorf("%s %s %s %v", a, b, c, v.Pairs())
	}
}
