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

// fakeAWS stands in for the aws CLI: objects are files under $FAKE_S3,
// their sha256 metadata a .meta file next to them, every upload a line in
// $FAKE_S3/.log. $FAKE_FAIL names a key whose first $FAKE_FAIL_TIMES
// uploads fail.
const fakeAWS = `#!/bin/sh
shift 2 # --endpoint-url URL
case "$1" in
s3api) # head-object --bucket B --key K --query Metadata.sha256 --output text
	key="$6"
	[ -f "$FAKE_S3/$key" ] || exit 254
	if [ -f "$FAKE_S3/$key.meta" ]; then cat "$FAKE_S3/$key.meta"; else echo None; fi
	exit 0 ;;
s3)
	src="$3" dst="$4"
	case "$src" in s3://*)
		f="$FAKE_S3/${src#s3://*/}"
		[ -f "$f" ] || exit 1
		cat "$f"; exit 0 ;;
	esac
	key="${dst#s3://*/}"
	if [ "$key" = "${FAKE_FAIL:-}" ]; then
		n=$(cat "$FAKE_S3/.fails" 2>/dev/null || echo 0)
		if [ "$n" -lt "$FAKE_FAIL_TIMES" ]; then echo $((n + 1)) > "$FAKE_S3/.fails"; exit 1; fi
	fi
	mkdir -p "$(dirname "$FAKE_S3/$key")"
	cp "$src" "$FAKE_S3/$key"
	shift 4
	while [ $# -gt 0 ]; do
		[ "$1" = --metadata ] && echo "${2#sha256=}" > "$FAKE_S3/$key.meta"
		shift
	done
	echo "$key" >> "$FAKE_S3/.log" ;;
esac
`

// publish lays out a release, then runs scripts/publish-r2.sh on it with
// the fake aws first on PATH.
func publish(t *testing.T, bucket string, env ...string) (string, error) {
	t.Helper()
	dist, scripts := fixture(t, true)
	out := filepath.Join(t.TempDir(), "publish")
	notes := writeFile(t, "- version: v0.1.0\n  date: 2026-10-16\n  title: First.\n  items: [a proxy]\n")
	if err := run([]string{"-dist", dist, "-out", out, "-scripts", scripts, "-notes", notes}); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "aws"), []byte(fakeAWS), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "../../scripts/publish-r2.sh", out)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_S3="+bucket, "R2_ACCOUNT_ID=acct", "R2_BUCKET=b", "PUBLISH_PAUSE=0")
	cmd.Env = append(cmd.Env, env...)
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func uploads(t *testing.T, bucket string) []string {
	b, _ := os.ReadFile(filepath.Join(bucket, ".log"))
	return strings.Fields(string(b))
}

func TestPublish(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	bucket := t.TempDir()
	out, err := publish(t, bucket)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	keys := uploads(t, bucket)
	if keys[len(keys)-1] != "version.json" || keys[len(keys)-2] != "releases.json" || !strings.HasPrefix(keys[0], "v0.1.0/") {
		t.Errorf("order: %v", keys)
	}
	if m, err := os.ReadFile(filepath.Join(bucket, "v0.1.0", "checksums.txt.meta")); err != nil || len(strings.TrimSpace(string(m))) != 64 {
		t.Errorf("version folder files carry their sha256: %q %v", m, err)
	}

	// Published: version.json names the tag, nothing is uploaded again.
	out, err = publish(t, bucket)
	if err == nil || !strings.Contains(out, "already published") {
		t.Errorf("a published release must be refused: %v\n%s", err, out)
	}

	// Stopped half way (no version.json yet): same files are skipped.
	os.Remove(filepath.Join(bucket, "version.json"))
	os.Remove(filepath.Join(bucket, ".log"))
	out, err = publish(t, bucket)
	if err != nil || !strings.Contains(out, "already there v0.1.0/checksums.txt") {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	for _, k := range uploads(t, bucket) {
		if strings.HasPrefix(k, "v0.1.0/") {
			t.Errorf("resume uploaded %s again", k)
		}
	}

	// A version-folder file that differs, or lacks its sha256, is refused.
	os.Remove(filepath.Join(bucket, "version.json"))
	os.WriteFile(filepath.Join(bucket, "v0.1.0", "checksums.txt.meta"), []byte("0000\n"), 0o644)
	if out, err = publish(t, bucket); err == nil || !strings.Contains(out, "never changes") {
		t.Errorf("other content must be refused: %v\n%s", err, out)
	}
	os.Remove(filepath.Join(bucket, "v0.1.0", "checksums.txt.meta"))
	if out, err = publish(t, bucket); err == nil || !strings.Contains(out, "never changes") {
		t.Errorf("a file without sha256 must be refused: %v\n%s", err, out)
	}
}

func TestPublishRetries(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	bucket := t.TempDir()
	out, err := publish(t, bucket, "FAKE_FAIL=latest/promptgate-windows-amd64.exe", "FAKE_FAIL_TIMES=2")
	if err != nil || !strings.Contains(out, "try 3 of 5") {
		t.Fatalf("two timeouts are retried: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(bucket, "version.json")); err != nil {
		t.Error("the release completes after retries")
	}
	bucket = t.TempDir()
	out, err = publish(t, bucket, "FAKE_FAIL=latest/promptgate-windows-amd64.exe", "FAKE_FAIL_TIMES=9")
	if err == nil || !strings.Contains(out, "failed 5 times") {
		t.Errorf("gives up after five: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(bucket, "version.json")); err == nil {
		t.Error("version.json must not be uploaded when a file failed")
	}
}
