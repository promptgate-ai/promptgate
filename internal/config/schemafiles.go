// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package config

import (
	"fmt"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// resolveSchemaFiles replaces input_schema / output_schema paths with
// the documents they name. Paths are relative to the config file's
// directory; JSON and YAML both read (JSON is YAML).
func (c *Config) resolveSchemaFiles(dir string) error {
	for _, slug := range sortedKeys(c.Endpoints) {
		ep := c.Endpoints[slug]
		for _, f := range []struct {
			name string
			v    *any
		}{{"input_schema", &ep.InputSchema}, {"output_schema", &ep.OutputSchema}} {
			path, ok := (*f.v).(string)
			if !ok {
				continue
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return fmt.Errorf("endpoints.%s.%s: %w", slug, f.name, err)
			}
			var doc any
			if err := yaml.Unmarshal(raw, &doc); err != nil {
				return fmt.Errorf("endpoints.%s.%s: %s: %w", slug, f.name, path, err)
			}
			*f.v = doc
		}
		c.Endpoints[slug] = ep
	}
	return nil
}
