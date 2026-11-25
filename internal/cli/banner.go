// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"os"

	"github.com/promptgate-ai/promptgate/internal/console"
	"github.com/promptgate-ai/promptgate/internal/version"
)

const logo = `  ____                            _    ____       _
 |  _ \ _ __ ___  _ __ ___  _ __ | |_ / ___| __ _| |_ ___
 | |_) | '__/ _ \| '_ ` + "`" + ` _ \| '_ \| __| |  _ / _` + "`" + ` | __/ _ \
 |  __/| | | (_) | | | | | | |_) | |_| |_| | (_| | ||  __/
 |_|   |_|  \___/|_| |_| |_| .__/ \__|\____|\__,_|\__\___|
                           |_|
`

// terminal reports whether output goes to a terminal, where people read
// it; scripts, pipes and services get plain output.
func (a *App) terminal() bool {
	if a.Terminal != nil {
		return a.Terminal()
	}
	f, ok := a.Out.(*os.File)
	return ok && console.IsTerminal(f)
}

// color reports whether ANSI colours may be used.
func (a *App) color() bool { return a.terminal() && a.Getenv("NO_COLOR") == "" }

// banner prints the logo and version above human-facing output. It
// prints nothing unless output is a terminal, so scripted use and
// --json stay machine-readable.
func (a *App) banner() {
	if !a.terminal() || a.bannerShown {
		return
	}
	a.bannerShown = true
	if a.color() {
		fmt.Fprintf(a.Out, "\033[36m%s\033[0m", logo)
		fmt.Fprintf(a.Out, "  \033[1m%s\033[0m \033[2m· the self-hosted AI gateway\033[0m\n", version.Version)
		fmt.Fprint(a.Out, "  \033[2mby Akyros Labs · promptgate.dev\033[0m\n\n")
		return
	}
	fmt.Fprintf(a.Out, "%s  %s · the self-hosted AI gateway\n  by Akyros Labs · promptgate.dev\n\n", logo, version.Version)
}
