// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

// Command promptgate is the PromptGate gateway binary.
package main

import (
	"os"

	"github.com/promptgate-ai/promptgate/internal/cli"
)

func main() {
	os.Exit(cli.Execute(cli.NewApp(), os.Args[1:]))
}
