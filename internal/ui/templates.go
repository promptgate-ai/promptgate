// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"path"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/textdiff"
)

//go:embed templates
var templateFS embed.FS

// pageTemplate is the layout and components with one page's "content".
type pageTemplate struct{ t *template.Template }

// Execute renders the page through the layout.
func (p *pageTemplate) Execute(w io.Writer, data page) error {
	return p.t.ExecuteTemplate(w, "layout", data)
}

// funcs are available in every template.
func (u *UI) funcs() template.FuncMap {
	return template.FuncMap{
		// asset is the cache-busting URL of an embedded file.
		"asset": func(name string) (string, error) {
			p, err := u.assets.url(name)
			return u.opts.Mount + p, err
		},
		// link turns a UI path ("/logs") into a URL under the mount.
		"link": func(p string) string { return u.opts.Mount + p },
		"icon": icon,
		// dict passes several named values to a component.
		"dict": func(kv ...any) (map[string]any, error) {
			if len(kv)%2 != 0 {
				return nil, errors.New("dict: odd number of arguments")
			}
			m := make(map[string]any, len(kv)/2)
			for i := 0; i < len(kv); i += 2 {
				k, ok := kv[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: key %v is not a string", kv[i])
				}
				m[k] = kv[i+1]
			}
			return m, nil
		},
		"upper": strings.ToUpper,
		"lower": strings.ToLower,
		"count": func(n int) string { return count(int64(n)) },
		// list builds a slice, e.g. of tabs.
		"list":  func(v ...any) []any { return v },
		"meter": meter,
		// diffClass names a diff line's row style.
		"diffClass": func(op textdiff.Op) string {
			switch op {
			case textdiff.Delete:
				return "line-del"
			case textdiff.Insert:
				return "line-ins"
			}
			return "line-eq"
		},
		// initial is the first letter of a name, for avatars.
		"initial": func(s string) string {
			for _, r := range s {
				return strings.ToUpper(string(r))
			}
			return "?"
		},
	}
}

// parsePages builds one template per file in templates/pages, each on
// top of the shared layout and components.
func (u *UI) parsePages() (map[string]*pageTemplate, error) {
	base, err := template.New("base").Funcs(u.funcs()).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	files, err := fs.Glob(templateFS, "templates/pages/*.html")
	if err != nil {
		return nil, err
	}
	pages := make(map[string]*pageTemplate, len(files))
	for _, f := range files {
		t, err := base.Clone()
		if err != nil {
			return nil, err
		}
		if t, err = t.ParseFS(templateFS, f); err != nil {
			return nil, err
		}
		if t.Lookup("content") == nil {
			return nil, fmt.Errorf("%s: defines no \"content\"", f)
		}
		pages[strings.TrimSuffix(path.Base(f), ".html")] = &pageTemplate{t: t}
	}
	return pages, nil
}
