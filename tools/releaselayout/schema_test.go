// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// publishSchema runs scripts/publish-schema.sh with the fake aws.
func publishSchema(t *testing.T, bucket, schema, tag string) (string, error) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(fakeAWS), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "../../scripts/publish-schema.sh", schema, tag)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_S3="+bucket, "R2_ACCOUNT_ID=acct", "R2_SCHEMA_BUCKET=b", "PUBLISH_PAUSE=0")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func TestPublishSchema(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	bucket := t.TempDir()
	schema := writeFile(t, `{"$id": "https://schema.promptgate.dev/config.json"}`)
	if out, err := publishSchema(t, bucket, schema, "v0.13.0"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if keys := uploads(t, bucket); strings.Join(keys, " ") != "v0.13.0/config.json config.json" {
		t.Errorf("uploads: %v", keys)
	}

	// Again: the release's copy is there already, latest is written anew.
	os.Remove(filepath.Join(bucket, ".log"))
	if out, err := publishSchema(t, bucket, schema, "v0.13.0"); err != nil || !strings.Contains(out, "already there") {
		t.Fatalf("re-run: %v\n%s", err, out)
	}
	if keys := uploads(t, bucket); strings.Join(keys, " ") != "config.json" {
		t.Errorf("re-run uploads: %v", keys)
	}

	// Another schema under the same tag is refused.
	other := writeFile(t, `{"$id": "other"}`)
	if out, err := publishSchema(t, bucket, other, "v0.13.0"); err == nil || !strings.Contains(out, "never changes") {
		t.Errorf("a changed schema must be refused: %v\n%s", err, out)
	}

	// A pre-release gets its folder, not config.json.
	os.Remove(filepath.Join(bucket, ".log"))
	if out, err := publishSchema(t, bucket, other, "v0.14.0-rc1"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if keys := uploads(t, bucket); strings.Join(keys, " ") != "v0.14.0-rc1/config.json" {
		t.Errorf("pre-release uploads: %v", keys)
	}
}
