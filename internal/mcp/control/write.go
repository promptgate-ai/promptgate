// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package control

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/promptgate-ai/promptgate/internal/audit"
	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
	"github.com/promptgate-ai/promptgate/internal/configedit"
	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

const keyName = `{"type":"string","description":"the key's name"}`

func init() {
	register(tool{name: "key_create", write: true,
		desc: "Create a pg_ key and return it once. Restrictions are optional; empty means everything.",
		schema: `{"type":"object","required":["name"],"properties":{"name":` + keyName + `,` +
			`"providers":{"type":"array","items":{"type":"string"}},"endpoints":{"type":"array","items":{"type":"string"}},` +
			`"mcp":{"type":"array","items":{"type":"string"},"description":"MCP servers or server/tool"},` +
			`"apis":{"type":"array","items":{"type":"string"},"description":"API Gateway APIs"},` +
			`"access":{"type":"object","additionalProperties":{"enum":["read","write","full"]},` +
			`"description":"what the key may do per \"*\", \"mcp:server\", \"mcp:server/tool\" or \"api:name\"; unset is full"},` +
			`"approve":{"type":"string","enum":["off","write","delete"],"description":"hold MCP tool calls that write or delete until a person says yes"},` +
			`"control":{"type":"string","enum":["none","read","write"]},` +
			`"users":{"type":"string","enum":["optional","required","ignore"]}}}`,
		run: keyCreate})
	for _, a := range []struct{ name, desc string }{
		{"key_rotate", "Give a pg_ key a new secret, returned once; the old one stops working."},
		{"key_disable", "Revoke a pg_ key; it can be enabled again."},
		{"key_enable", "Enable a revoked pg_ key."},
	} {
		register(tool{name: a.name, write: true, desc: a.desc,
			schema: `{"type":"object","required":["name"],"properties":{"name":` + keyName + `}}`, run: keyAction(a.name)})
	}
}

func keyCreate(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
	var a struct {
		Name                            string
		Providers, Endpoints, MCP, APIs []string
		Control, Users, Approve         string
		Access                          map[string]config.AccessLevel
	}
	if err := decode(args, &a); err != nil {
		return nil, err
	}
	if a.Name == "" {
		return nil, errors.New("name is required")
	}
	if slices.ContainsFunc(c.o.Snapshot().Config.Keys, func(k config.Key) bool { return k.Name == a.Name }) {
		return nil, conflict{fmt.Errorf("a key named %q already exists", a.Name)}
	}
	file, keys, err := c.keysFile()
	if err != nil {
		return nil, err
	}
	plain, hash, err := auth.Generate()
	if err != nil {
		return nil, err
	}
	k := config.Key{Name: a.Name, Hash: hash, Providers: a.Providers, Endpoints: a.Endpoints, MCP: a.MCP, APIs: a.APIs,
		Control: config.ControlLevel(a.Control), Users: config.UserPolicy(a.Users), Access: a.Access,
		Approve: config.AccessClass(a.Approve)}
	if k.Approve == config.ApproveOff {
		k.Approve = ""
	}
	if k.Control == config.ControlNone {
		k.Control = "" // the default stays out of the file
	}
	if k.Users == config.UsersOptional {
		k.Users = ""
	}
	if err := c.saveKeys(ctx, who, file, append(keys, k), "key_create", a.Name); err != nil {
		return nil, err
	}
	return map[string]any{"name": a.Name, "key": plain,
		"note": "Shown once — store it now. PromptGate keeps only a hash; key_rotate gives a new one."}, nil
}

func keyAction(action string) func(context.Context, *Control, Caller, jsontext.Value) (any, error) {
	return func(ctx context.Context, c *Control, who Caller, args jsontext.Value) (any, error) {
		var a struct{ Name string }
		if err := decode(args, &a); err != nil {
			return nil, err
		}
		if action == "key_disable" && a.Name == who.Key {
			return nil, fmt.Errorf("key %q can't revoke itself — use another key with control: write, the web UI or the CLI", a.Name)
		}
		file, keys, err := c.keysFile()
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(keys, func(k config.Key) bool { return k.Name == a.Name })
		if i < 0 {
			if slices.ContainsFunc(c.o.Snapshot().Config.Keys, func(k config.Key) bool { return k.Name == a.Name }) {
				return nil, fmt.Errorf("key %q is defined in the config file itself; change it there", a.Name)
			}
			return nil, notFound{fmt.Errorf("no key named %q", a.Name)}
		}
		out := map[string]any{"name": a.Name}
		switch action {
		case "key_rotate":
			plain, hash, err := auth.Generate()
			if err != nil {
				return nil, err
			}
			keys[i].Hash, out["key"] = hash, plain
			out["note"] = "Shown once — store it now; the previous secret no longer works."
		case "key_disable":
			keys[i].Disabled, out["disabled"] = true, true
		case "key_enable":
			keys[i].Disabled, out["disabled"] = false, false
		}
		if err := c.saveKeys(ctx, who, file, keys, action, a.Name); err != nil {
			return nil, err
		}
		return out, nil
	}
}

func (c *Control) keysFile() (*configedit.File, []config.Key, error) {
	f, err := configedit.Read(c.o.Snapshot().Config.KeysPath(c.o.ConfigPath))
	if err != nil {
		return nil, nil, err
	}
	keys, err := config.ParseKeysFile(f.Raw)
	return f, keys, err
}

func (c *Control) saveKeys(ctx context.Context, who Caller, f *configedit.File, keys []config.Key, action, name string) error {
	raw, err := config.KeysFileBytes(keys)
	if err != nil {
		return err
	}
	return c.save(ctx, who, f.Path, f.Hash, raw, action, name)
}

// editConfig changes the config file (or another YAML file, such as an
// endpoint's) through the checked path.
func (c *Control) editConfig(ctx context.Context, who Caller, path string, change func(*configedit.Doc) error, action, detail string) error {
	cur, err := configedit.Read(path)
	if err != nil {
		return err
	}
	d, err := configedit.Parse(cur.Raw)
	if err != nil {
		return err
	}
	if err := change(d); err != nil {
		return err
	}
	raw, err := d.Bytes()
	if err != nil {
		return err
	}
	return c.save(ctx, who, path, cur.Hash, raw, action, detail)
}

// save writes a file like the web UI does — validated, backed up,
// reloaded — and records the change in the audit trail as mcp:<key>
// (api:<key> from the Management API).
func (c *Control) save(ctx context.Context, who Caller, path, base string, raw []byte, action, detail string) error {
	res, err := c.writer(ctx).Save(path, base, raw)
	var invalid *configedit.InvalidError
	switch {
	case errors.Is(err, configedit.ErrConflict):
		return conflict{errors.New("the file changed meanwhile; read it again and retry")}
	case errors.As(err, &invalid):
		return fmt.Errorf("refused — the config would be invalid: %v", invalid)
	case err != nil:
		return err
	case res.Unchanged:
		return nil
	}
	removed, added := textdiff.Count(res.Diff)
	if err := c.o.Audit(ctx, audit.Entry{Time: c.o.Now(), Actor: who.actor(), Action: action, IP: who.IP,
		Detail: fmt.Sprintf("%s in %s: -%d +%d lines", detail, filepath.Base(path), removed, added)}); err != nil {
		return saved{fmt.Errorf("saved, but the audit trail failed: %v", err)}
	}
	if res.ApplyErr != nil {
		return saved{fmt.Errorf("saved, but the gateway could not load it and keeps the previous config: %v", res.ApplyErr)}
	}
	return nil
}
