// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package apigw

import (
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/promptgate-ai/promptgate/internal/config"
)

// joinTarget joins the escaped path below the API name to the API's
// base URL. Encoded slashes stay encoded (GitLab's group%2Fproject), but
// no segment may climb above the base path, however it is written:
// "..", "%2e%2e", ".%2E", "..\" and the like are refused — and "..;x",
// which Tomcat and other servlet containers read as "..".
func joinTarget(api config.API, rest, rawQuery string) (string, error) {
	for _, seg := range strings.Split(rest, "/") {
		dec, err := url.PathUnescape(seg)
		if err != nil {
			return "", fmt.Errorf("invalid path: %w", err)
		}
		if strings.ContainsAny(dec, "\x00") {
			return "", errors.New("invalid path: NUL byte")
		}
		for _, part := range strings.FieldsFunc(dec, func(r rune) bool { return r == '/' || r == '\\' }) {
			if i := strings.IndexByte(part, ';'); i >= 0 { // path parameters: "..;jsessionid=x"
				part = part[:i]
			}
			if part == ".." || part == "." {
				return "", errors.New("invalid path: . and .. segments are not allowed")
			}
		}
		if dec == "." || dec == ".." {
			return "", errors.New("invalid path: . and .. segments are not allowed")
		}
	}
	target := api.URL
	if rest != "" {
		target = strings.TrimSuffix(target, "/") + rest
	}
	if rawQuery != "" && api.Query != config.APIQueryDrop {
		target += "?" + rawQuery
	}
	if _, err := url.Parse(target); err != nil {
		return "", fmt.Errorf("invalid path: %w", err)
	}
	return target, nil
}
