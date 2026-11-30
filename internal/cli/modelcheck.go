// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/promptgate-ai/promptgate/internal/gguf"
)

func newModelCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{Use: "model", Short: "Check local model files before running them"}
	var asJSON bool
	check := &cobra.Command{
		Use:   "check <file.gguf>…",
		Short: "Look for what a GGUF model file shouldn't carry",
		Long: "check reads a GGUF file's header — never the model itself, and nothing is\n" +
			"run — and reports data after the model's last tensor (where poisoned models\n" +
			"have hidden executables) and chat templates that make the model write\n" +
			"commands, URLs or base64. Exit 0: nothing found; 1: something found; 2: a\n" +
			"file couldn't be read as GGUF.",
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			found, broken := false, false
			for _, path := range args {
				rep, err := checkModel(path)
				if err != nil {
					broken = true
					fmt.Fprintf(app.Err, "%s: %v\n", path, err)
					continue
				}
				found = found || len(rep.Findings) > 0
				if asJSON {
					if err := json.NewEncoder(app.Out).Encode(struct {
						File string `json:"file"`
						*gguf.Report
					}{path, rep}); err != nil {
						return err
					}
					continue
				}
				printModelReport(app, path, rep)
			}
			switch {
			case broken:
				return exitCode(2)
			case found:
				return exitCode(1)
			}
			return nil
		},
	}
	check.Flags().BoolVar(&asJSON, "json", false, "one JSON object per file")
	cmd.AddCommand(check)
	return cmd
}

func checkModel(path string) (*gguf.Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	rep, err := gguf.Check(f, st.Size())
	if errors.Is(err, gguf.ErrNotGGUF) {
		return nil, errors.New("not a GGUF file (only GGUF is checked)")
	}
	return rep, err
}

func printModelReport(app *App, path string, rep *gguf.Report) {
	if len(rep.Findings) == 0 {
		fmt.Fprintf(app.Out, "%s: nothing found (GGUF v%d, %d tensors)\n", path, rep.Version, rep.Tensors)
	} else {
		fmt.Fprintf(app.Out, "%s: %d finding(s) — don't run it until you know why\n", path, len(rep.Findings))
		for _, f := range rep.Findings {
			fmt.Fprintf(app.Out, "  %-16s %s: %s\n", f.Kind, f.Where, f.Detail)
		}
	}
	if rep.Unchecked != "" {
		fmt.Fprintf(app.Out, "  note: the end of the file wasn't checked — %s\n", rep.Unchecked)
	}
}
