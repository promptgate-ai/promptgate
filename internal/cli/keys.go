// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/auth"
	"github.com/promptgate-ai/promptgate/internal/config"
)

func newKeysCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Create, list and revoke pg_ access keys",
		Long: "pg_ keys let clients use the server-side provider keys. They are stored\n" +
			"as SHA-256 hashes in keys.yaml next to the config; a running gateway\n" +
			"picks up changes within seconds.",
	}
	cmd.AddCommand(newKeysCreate(app), newKeysList(app),
		newKeysToggle(app, "revoke", "Disable a key (reversible with enable)", true),
		newKeysToggle(app, "enable", "Re-enable a revoked key", false),
		newKeysDelete(app))
	return cmd
}

// keyFile is the keys file plus the names that live inline in the config.
type keyFile struct {
	path   string
	keys   []config.Key
	inline []string
	cfg    *config.Config
}

func (a *App) openKeys() (*keyFile, error) {
	l, err := a.load()
	if err != nil {
		return nil, err
	}
	keys, err := config.LoadKeysFile(l.src.KeysPath)
	if err != nil {
		return nil, err
	}
	kf := &keyFile{path: l.src.KeysPath, keys: keys, cfg: l.cfg}
	for _, k := range l.cfg.Keys {
		if !slices.ContainsFunc(keys, func(f config.Key) bool { return f.Name == k.Name }) {
			kf.inline = append(kf.inline, k.Name)
		}
	}
	return kf, nil
}

func (kf *keyFile) index(name string) int {
	return slices.IndexFunc(kf.keys, func(k config.Key) bool { return k.Name == name })
}

func newKeysCreate(app *App) *cobra.Command {
	var providers, endpoints, mcpRefs, apis []string
	var users, control string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a key and print it once",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kf, err := app.openKeys()
			if err != nil {
				return err
			}
			name := args[0]
			if kf.index(name) >= 0 || slices.Contains(kf.inline, name) {
				return fmt.Errorf("a key named %q already exists", name)
			}
			for _, p := range providers {
				if _, ok := app.Catalog.Get(p); !ok {
					return fmt.Errorf("unknown provider %q (available: %s)", p, strings.Join(app.Catalog.Names(), ", "))
				}
			}
			l, err := app.load()
			if err != nil {
				return err
			}
			for _, e := range endpoints {
				if _, ok := l.cfg.Endpoints[e]; !ok {
					return fmt.Errorf("unknown endpoint %q", e)
				}
			}
			for _, a := range apis {
				if _, ok := l.cfg.APIs[a]; !ok {
					return fmt.Errorf("unknown API %q", a)
				}
			}
			policy := config.UserPolicy(users)
			if policy == config.UsersOptional {
				policy = "" // the default stays out of keys.yaml
			}
			if err := policy.Validate(); err != nil {
				return fmt.Errorf("--users: %w", err)
			}
			plain, hash, err := auth.Generate()
			if err != nil {
				return err
			}
			level := config.ControlLevel(control)
			if err := level.Validate(); err != nil {
				return fmt.Errorf("--control: %w", err)
			}
			if level == config.ControlNone {
				level = "" // the default stays out of keys.yaml
			}
			kf.keys = append(kf.keys, config.Key{Name: name, Hash: hash, Providers: providers, Endpoints: endpoints, Users: policy,
				MCP: mcpRefs, APIs: apis, Control: level})
			if len(mcpRefs) > 0 {
				// MCP servers and tools are checked with the whole config, as
				// the gateway will load it.
				raw, err := config.KeysFileBytes(kf.keys)
				if err != nil {
					return err
				}
				if _, _, err := config.Load(config.Options{Path: l.path, Getenv: app.Getenv, Flags: app.flags,
					Files: config.Overlay{filepath.Clean(kf.path): raw}}); err != nil {
					return err
				}
			}
			if err := app.saveKeys(kf, "key.created", name); err != nil {
				return err
			}
			return app.printNewKey(name, plain)
		},
	}
	cmd.Flags().StringSliceVar(&providers, "provider", nil, "restrict the key to these providers (repeatable)")
	cmd.Flags().StringSliceVar(&endpoints, "endpoint", nil, "restrict the key to these AI Gateway endpoints (repeatable)")
	cmd.Flags().StringSliceVar(&mcpRefs, "mcp", nil, "restrict the key to these MCP servers or server/tool (repeatable)")
	cmd.Flags().StringSliceVar(&apis, "api", nil, "restrict the key to these API Gateway APIs (repeatable)")
	cmd.Flags().StringVar(&control, "control", "none", "PromptGate's own MCP tools: none, read or write")
	cmd.Flags().StringVar(&users, "users", "optional",
		"user ids: optional, required (reject requests without one) or ignore (key held by end users)")
	return cmd
}

func (a *App) printNewKey(name, plain string) error {
	_, err := fmt.Fprintf(a.Out, `Created key %q — copy it now, it is not shown again:

  %s

Use it like a provider key:
  export OPENAI_API_KEY=%s       # with OPENAI_BASE_URL pointing at PromptGate
  export ANTHROPIC_API_KEY=%s    # with ANTHROPIC_BASE_URL pointing at PromptGate
`, name, plain, plain, plain)
	return err
}

type keyRow struct {
	Name      string   `json:"name"`
	Source    string   `json:"source"`
	Providers []string `json:"providers"`
	Endpoints []string `json:"endpoints"`
	MCP       []string `json:"mcp"`
	APIs      []string `json:"apis"`
	Control   string   `json:"control"`
	Users     string   `json:"users"`
	Status    string   `json:"status"`
}

func newKeysList(app *App) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List keys (never their secrets)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			l, err := app.load()
			if err != nil {
				return err
			}
			kf, err := app.openKeys()
			if err != nil {
				return err
			}
			rows := []keyRow{}
			for _, k := range l.cfg.Keys {
				src := "keys file"
				if slices.Contains(kf.inline, k.Name) {
					src = "config"
				}
				status := "active"
				if k.Disabled {
					status = "revoked"
				}
				users := string(k.Users)
				if users == "" {
					users = string(config.UsersOptional)
				}
				control := string(k.Control)
				if control == "" {
					control = string(config.ControlNone)
				}
				rows = append(rows, keyRow{Name: k.Name, Source: src, Providers: k.Providers, Endpoints: k.Endpoints, MCP: k.MCP, APIs: k.APIs,
					Control: control, Users: users, Status: status})
			}
			if asJSON {
				return json.NewEncoder(app.Out).Encode(rows)
			}
			if len(rows) == 0 {
				_, err := fmt.Fprintln(app.Out, "No keys yet — create one with `promptgate keys create <name>`.")
				return err
			}
			w := tabwriter.NewWriter(app.Out, 0, 4, 2, ' ', 0)
			fmt.Fprintln(w, "NAME\tSTATUS\tPROVIDERS\tENDPOINTS\tMCP\tAPIS\tCONTROL\tUSERS\tSOURCE")
			for _, r := range rows {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.Status, allOr(r.Providers), allOr(r.Endpoints), allOr(r.MCP),
					allOr(r.APIs), r.Control, r.Users, r.Source)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print as JSON")
	return cmd
}

func newKeysToggle(app *App, use, short string, disable bool) *cobra.Command {
	return &cobra.Command{
		Use:   use + " <name>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kf, i, err := app.fileKey(args[0])
			if err != nil {
				return err
			}
			kf.keys[i].Disabled = disable
			if err := app.saveKeys(kf, map[bool]string{true: "key.disabled", false: "key.enabled"}[disable], args[0]); err != nil {
				return err
			}
			_, err = fmt.Fprintf(app.Out, "Key %q %sd.\n", args[0], use)
			return err
		},
	}
}

func newKeysDelete(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a key permanently",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			kf, i, err := app.fileKey(args[0])
			if err != nil {
				return err
			}
			kf.keys = slices.Delete(kf.keys, i, i+1)
			if err := app.saveKeys(kf, "key.deleted", args[0]); err != nil {
				return err
			}
			_, err = fmt.Fprintf(app.Out, "Key %q deleted.\n", args[0])
			return err
		},
	}
}

// fileKey finds a key that the CLI may change: inline config keys are
// owned by whoever manages the config file (often Git).
func (a *App) fileKey(name string) (*keyFile, int, error) {
	kf, err := a.openKeys()
	if err != nil {
		return nil, 0, err
	}
	if slices.Contains(kf.inline, name) {
		return nil, 0, fmt.Errorf("key %q is defined in the config file — change it there", name)
	}
	i := kf.index(name)
	if i < 0 {
		return nil, 0, fmt.Errorf("no key named %q", name)
	}
	return kf, i, nil
}

// allOr lists names, or "all" for an empty restriction.
func allOr(names []string) string {
	if len(names) == 0 {
		return "all"
	}
	return strings.Join(names, ", ")
}
