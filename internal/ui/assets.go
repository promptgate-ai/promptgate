// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"sort"
	"strings"
)

//go:embed assets
var assetFS embed.FS

// asset is one file served under /static/, named by its content hash so
// browsers may cache it forever.
type asset struct {
	name  string // hashed, e.g. app.3f2a1b9c0d.css
	ctype string
	body  []byte
}

// assets maps a logical name (app.css) to its asset and serves hashed
// names. Built once at start: CSS and JS parts are bundled in file-name
// order, and url("x.woff2") references in the CSS are rewritten to the
// hashed names.
type assets struct {
	byName   map[string]*asset
	byHashed map[string]*asset
}

func loadAssets() (*assets, error) {
	a := &assets{byName: map[string]*asset{}, byHashed: map[string]*asset{}}
	files := map[string][]byte{}
	err := fs.WalkDir(assetFS, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := assetFS.ReadFile(p)
		if err != nil {
			return err
		}
		switch dir := path.Dir(p); dir {
		case "assets/css", "assets/js":
			// Bundled below.
		default:
			files[path.Base(p)] = b
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, b := range files {
		a.add(name, b)
	}
	js, err := bundle("assets/js")
	if err != nil {
		return nil, err
	}
	a.add("app.js", js)
	css, err := bundle("assets/css")
	if err != nil {
		return nil, err
	}
	// Fonts and images are hashed first, so the CSS can point at them.
	for name, f := range a.byName {
		css = bytes.ReplaceAll(css, []byte(`url("`+name+`")`), []byte(`url("`+f.name+`")`))
	}
	a.add("app.css", css)
	return a, nil
}

// bundle joins the files of dir in name order.
func bundle(dir string) ([]byte, error) {
	entries, err := assetFS.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	var out bytes.Buffer
	for _, n := range names {
		b, err := assetFS.ReadFile(dir + "/" + n)
		if err != nil {
			return nil, err
		}
		out.Write(b)
		out.WriteByte('\n')
	}
	return out.Bytes(), nil
}

func (a *assets) add(name string, body []byte) {
	sum := sha256.Sum256(body)
	ext := path.Ext(name)
	f := &asset{
		name:  strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:5]) + ext,
		ctype: mime.TypeByExtension(ext),
		body:  body,
	}
	if ext == ".woff2" {
		f.ctype = "font/woff2" // not in every OS mime table
	}
	a.byName[name], a.byHashed[f.name] = f, f
}

// url is the path of a logical asset below the UI's root.
func (a *assets) url(name string) (string, error) {
	f, ok := a.byName[name]
	if !ok {
		return "", fmt.Errorf("unknown asset %q", name)
	}
	return "/static/" + f.name, nil
}

// serve answers GET /static/{file}.
func (a *assets) serve(w http.ResponseWriter, r *http.Request) {
	f, ok := a.byHashed[r.PathValue("file")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	_, _ = w.Write(f.body)
}
