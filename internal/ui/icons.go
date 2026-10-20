// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"fmt"
	"html/template"
)

// icons are 16×16 line icons (from the v1 design system), drawn with
// the current text colour.
var icons = map[string]string{
	"dashboard":    `<rect x="1.5" y="1.5" width="5" height="5" rx="1"/><rect x="9.5" y="1.5" width="5" height="5" rx="1"/><rect x="1.5" y="9.5" width="5" height="5" rx="1"/><rect x="9.5" y="9.5" width="5" height="5" rx="1"/>`,
	"endpoints":    `<circle cx="4" cy="8" r="2.5"/><circle cx="12" cy="4" r="2.5"/><circle cx="12" cy="12" r="2.5"/><path d="M6.5 7 L9.5 5 M6.5 9 L9.5 11"/>`,
	"metrics":      `<path d="M2 13 L5.5 7 L8.5 10 L14 3"/>`,
	"logs":         `<path d="M2 4 H14 M2 8 H10 M2 12 H12"/>`,
	"playground":   `<path d="M5.5 3 L11 8 L5.5 13"/>`,
	"tokens":       `<rect x="2" y="5" width="12" height="7" rx="1.5"/><path d="M5 5 V3.5 A3 3 0 0 1 11 3.5 V5"/>`,
	"creds":        `<circle cx="6" cy="8" r="4"/><path d="M9.5 6 L14 6 M14 6 V8.5 M12 6 V8"/>`,
	"providers":    `<rect x="2" y="2" width="12" height="12" rx="2"/><circle cx="8" cy="8" r="2.5"/>`,
	"packages":     `<path d="M8 1.5 L14.5 5 L8 8.5 L1.5 5 Z"/><path d="M1.5 5 V11 L8 14.5 L14.5 11 V5"/>`,
	"audit":        `<path d="M4 2 H12 V14 H4 Z"/><path d="M6.5 5.5 H11 M6.5 8 H9.5 M6.5 10.5 H10"/>`,
	"settings":     `<circle cx="8" cy="8" r="2"/><path d="M8 1.5 V4 M8 12 V14.5 M1.5 8 H4 M12 8 H14.5 M3.4 3.4 L5.2 5.2 M10.8 10.8 L12.6 12.6 M3.4 12.6 L5.2 10.8 M10.8 5.2 L12.6 3.4"/>`,
	"team":         `<circle cx="6" cy="5" r="2.5"/><path d="M1.5 14 C1.5 10.5 3 9 6 9 S10.5 10.5 10.5 14"/><circle cx="11.5" cy="5.5" r="1.8"/><path d="M14.5 13 C14.5 10.8 13.5 10 11.5 10"/>`,
	"search":       `<circle cx="7" cy="7" r="4.5"/><path d="M10.5 10.5 L14 14"/>`,
	"sun":          `<circle cx="8" cy="8" r="3"/><path d="M8 2 V3.5 M8 12.5 V14 M2 8 H3.5 M12.5 8 H14 M3.8 3.8 L4.8 4.8 M11.2 11.2 L12.2 12.2 M3.8 12.2 L4.8 11.2 M11.2 4.8 L12.2 3.8"/>`,
	"moon":         `<path d="M13 9.5 A5.5 5.5 0 1 1 6.5 3 A4.2 4.2 0 0 0 13 9.5Z"/>`,
	"bell":         `<path d="M4 6.5 A4 4 0 0 1 12 6.5 V9.5 L13.5 12 H2.5 L4 9.5Z"/><path d="M6.5 12 V13 A1.5 1.5 0 0 0 9.5 13 V12"/>`,
	"plus":         `<path d="M8 3 V13 M3 8 H13"/>`,
	"chevron-down": `<path d="M4 6 L8 10 L12 6"/>`,
	"arrow-right":  `<path d="M3 8 H13 M9.5 4.5 L13 8 L9.5 11.5"/>`,
	"external":     `<path d="M12 9 V13 H3 V4 H7 M10 2 H14 V6 M7.5 8.5 L14 2"/>`,
	"copy":         `<rect x="4.5" y="4.5" width="8" height="9" rx="1"/><path d="M3 11 V3 a1 1 0 0 1 1 -1 H11"/>`,
	"menu":         `<path d="M2 4 H14 M2 8 H14 M2 12 H14"/>`,
	"cost":         `<circle cx="8" cy="8" r="6"/><path d="M10 5.5 H7 A1.5 1.5 0 0 0 7 8.5 H9 A1.5 1.5 0 0 1 9 11.5 H6 M8 4 V5.5 M8 11.5 V13"/>`,
	"shield":       `<path d="M8 1.5 L13.5 3.5 V8 C13.5 11 11 13.5 8 14.5 C5 13.5 2.5 11 2.5 8 V3.5 Z"/>`,
	"file":         `<path d="M4 1.5 H10 L13 4.5 V14.5 H4 Z M10 1.5 V4.5 H13"/>`,
	"warn":         `<path d="M8 6 V9 M8 11.5 V11.6 M2 13.5 H14 L8 2.5 Z"/>`,
	"trash":        `<path d="M2.5 4.5 H13.5 M6.5 7 V11.5 M9.5 7 V11.5 M3.5 4.5 L4.2 13 A1.3 1.3 0 0 0 5.5 14.2 H10.5 A1.3 1.3 0 0 0 11.8 13 L12.5 4.5 M6 4.5 V2.5 H10 V4.5"/>`,
	"dots":         `<circle cx="8" cy="3" r="1.2"/><circle cx="8" cy="8" r="1.2"/><circle cx="8" cy="13" r="1.2"/>`,
}

// icon renders a named icon at size pixels; unknown names draw a circle
// so a typo is visible rather than silent.
func icon(name string, size int) template.HTML {
	body, ok := icons[name]
	if !ok {
		body = `<circle cx="8" cy="8" r="6"/>`
	}
	fill := `fill="none" stroke="currentColor" stroke-width="1.4"`
	if name == "dots" {
		fill = `fill="currentColor"`
	}
	// The markup is ours and constant; size is an int.
	return template.HTML(fmt.Sprintf( //nolint:gosec // constant markup
		`<svg width="%d" height="%d" viewBox="0 0 16 16" %s aria-hidden="true">%s</svg>`, size, size, fill, body))
}
