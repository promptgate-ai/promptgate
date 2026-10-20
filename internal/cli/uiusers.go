// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/password"
	"github.com/promptgate-ai/promptgate/internal/store"
)

var userNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{0,63}$`)

func newUICommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ui",
		Short: "Manage the web UI's users",
		Long: "The web UI's users live in the request log's database. These commands\n" +
			"work with or without a running gateway.",
	}
	users := &cobra.Command{Use: "users", Short: "List, add and remove web UI users", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return app.listUIUsers(cmd.Context()) }}
	users.AddCommand(
		&cobra.Command{Use: "list", Short: "List the users", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error { return app.listUIUsers(cmd.Context()) }},
		newUISetPassword(app, "add <name>", "Add a user", true),
		&cobra.Command{Use: "remove <name>", Short: "Remove a user and end their sessions", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error { return app.removeUIUser(cmd.Context(), args[0]) }},
	)
	cmd.AddCommand(users, newUISetPassword(app, "passwd <name>", "Set a user's password and end their sessions", false))
	return cmd
}

// openAccounts opens the UI's users in the configured request log.
func (a *App) openAccounts() (*store.Accounts, string, error) {
	l, err := a.load()
	if err != nil {
		return nil, "", err
	}
	path, err := a.logPath(l.cfg)
	if err != nil {
		return nil, "", err
	}
	if path == "" {
		return nil, "", errors.New("the web UI keeps its users in the request log, and logging.store is off")
	}
	acc, err := store.OpenAccounts(path)
	return acc, path, err
}

func (a *App) listUIUsers(ctx context.Context) error {
	acc, _, err := a.openAccounts()
	if err != nil {
		return err
	}
	defer acc.Close()
	users, err := acc.Users(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		fmt.Fprintln(a.Out, "No users yet — the gateway creates admin on its next start.")
		return nil
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCREATED\tLAST SIGN-IN\tNOTE")
	for _, u := range users {
		last, note := "never", ""
		if !u.LastLogin.IsZero() {
			last = u.LastLogin.Local().Format("2006-01-02 15:04")
		}
		if u.MustChange {
			note = "must choose a new password"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", u.Name, u.Created.Local().Format("2006-01-02 15:04"), last, note)
	}
	return tw.Flush()
}

func newUISetPassword(app *App, use, short string, add bool) *cobra.Command {
	var fromStdin bool
	cmd := &cobra.Command{
		Use:   use,
		Short: short,
		Long: short + ".\n\nIn a terminal you type the password twice. Otherwise --password-stdin\n" +
			"reads it from the first line of stdin; without it a random password is\n" +
			"printed, which the user must change at the next sign-in.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return app.setUIPassword(cmd.Context(), args[0], add, fromStdin)
		},
	}
	cmd.Flags().BoolVar(&fromStdin, "password-stdin", false, "read the password from stdin")
	return cmd
}

func (a *App) setUIPassword(ctx context.Context, name string, add, fromStdin bool) error {
	if !userNameRe.MatchString(name) {
		return fmt.Errorf("%q is not a valid name: letters, digits, . _ @ -, up to 64 characters", name)
	}
	acc, dbPath, err := a.openAccounts()
	if err != nil {
		return err
	}
	defer acc.Close()
	if _, err := acc.GetUser(ctx, name); add && err == nil {
		return fmt.Errorf("a user named %q already exists", name)
	} else if !add && errors.Is(err, store.ErrNoUser) {
		return fmt.Errorf("no user named %q (add one with promptgate ui users add)", name)
	} else if err != nil && !errors.Is(err, store.ErrNoUser) {
		return err
	}
	pw, generated, err := a.readNewPassword(fromStdin)
	if err != nil {
		return err
	}
	h, err := password.Hash(pw)
	if err != nil {
		return err
	}
	action := "password"
	if add {
		action, err = "user_add", acc.AddUser(ctx, name, h, generated)
	} else {
		err = acc.SetPassword(ctx, name, h, generated)
	}
	if err != nil {
		return err
	}
	_ = acc.Audit(ctx, store.AuditEntry{User: "cli", Action: action, Detail: name})
	forgetInitialPassword(filepath.Join(filepath.Dir(dbPath), initialPasswordFile), name)
	switch {
	case generated:
		fmt.Fprintf(a.Out, "%s's password: %s\n(shown once — it must be changed at the next sign-in)\n", name, pw)
	case add:
		fmt.Fprintf(a.Out, "Added %s.\n", name)
	default:
		fmt.Fprintf(a.Out, "Changed %s's password; their sessions have ended.\n", name)
	}
	return nil
}

// readNewPassword asks twice in a terminal, reads a line with
// fromStdin, or makes one up.
func (a *App) readNewPassword(fromStdin bool) (pw string, generated bool, err error) {
	switch {
	case fromStdin:
		in := a.In
		if in == nil {
			in = os.Stdin
		}
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
		pw = strings.TrimRight(line, "\r\n")
	case a.interactive():
		p := a.prompter()
		if pw, err = p.password("New password"); err != nil {
			return "", false, err
		}
		again, err := p.password("Repeat it")
		if err != nil {
			return "", false, err
		}
		if again != pw {
			return "", false, errors.New("the passwords don't match")
		}
	default:
		return password.Random(20), true, nil
	}
	return pw, false, password.Check(pw)
}

func (a *App) removeUIUser(ctx context.Context, name string) error {
	acc, _, err := a.openAccounts()
	if err != nil {
		return err
	}
	defer acc.Close()
	if n, err := acc.CountUsers(ctx); err == nil && n == 1 {
		if _, err := acc.GetUser(ctx, name); err == nil {
			return errors.New("that is the last user — add another one first, or set a new password with promptgate ui passwd")
		}
	}
	if err := acc.RemoveUser(ctx, name); errors.Is(err, store.ErrNoUser) {
		return fmt.Errorf("no user named %q", name)
	} else if err != nil {
		return err
	}
	_ = acc.Audit(ctx, store.AuditEntry{User: "cli", Action: "user_remove", Detail: name})
	fmt.Fprintf(a.Out, "Removed %s; their sessions have ended.\n", name)
	return nil
}
