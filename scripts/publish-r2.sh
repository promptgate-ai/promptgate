#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Uploads the bucket layout built by tools/releaselayout to Cloudflare R2
# (install.promptgate.dev). Runs only in the release workflow on a tag.
#
#   scripts/publish-r2.sh [dist/publish]
#
# Environment: R2_ACCOUNT_ID, R2_BUCKET, AWS_ACCESS_KEY_ID,
# AWS_SECRET_ACCESS_KEY. DRY_RUN=1 prints the commands instead;
# PUBLISH_TRIES and PUBLISH_PAUSE tune the retries
# (tools/releaselayout/publish_test.go runs it against a fake aws).
#
# Order matters: the immutable version folder first, then latest/, then
# the install scripts and releases.json (promptgate.dev), and version.json
# last - clients never see a manifest that points at files which are not
# uploaded yet.
#
# Every upload is retried (R2 times out now and then), and a release that
# stopped half way can be published again: files of the version folder
# that are already there with the same SHA-256 are skipped, a different
# file is refused - a version folder never changes. Once version.json
# names the version, it is published and the script refuses.
set -eu

SRC="${1:-dist/publish}"
: "${R2_ACCOUNT_ID:?R2_ACCOUNT_ID is required}"
: "${R2_BUCKET:?R2_BUCKET is required}"
ENDPOINT="https://$R2_ACCOUNT_ID.r2.cloudflarestorage.com"
BUCKET="$R2_BUCKET"
DEST="s3://$BUCKET"
TRIES="${PUBLISH_TRIES:-5}"  # attempts per file
PAUSE="${PUBLISH_PAUSE:-2}"  # seconds before the second, doubled after

# R2 does not implement the newer default S3 integrity checksums.
export AWS_DEFAULT_REGION=auto
export AWS_REQUEST_CHECKSUM_CALCULATION=when_required
export AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
# The CLI's own retries, on top of the ones below.
export AWS_RETRY_MODE=standard
export AWS_MAX_ATTEMPTS=5

aws_() {
	if [ -n "${DRY_RUN:-}" ]; then
		echo "aws $*"
	else
		aws --endpoint-url "$ENDPOINT" "$@"
	fi
}

# sha256 reads the file from stdin: with a name, sha256sum escapes the
# hash ("\<hash>") when the path has a backslash (Windows).
sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | cut -d' ' -f1
	else
		shasum -a 256 <"$1" | cut -d' ' -f1
	fi
}

# put uploads one file, retrying with a growing pause: put <file> <key> [cp options].
put() {
	file="$1" key="$2"
	shift 2
	n=1 wait="$PAUSE"
	while ! aws_ s3 cp "$file" "$DEST/$key" --only-show-errors "$@"; do
		if [ "$n" -ge "$TRIES" ]; then
			echo "publish-r2: $key failed $n times" >&2
			return 1
		fi
		echo "publish-r2: $key failed, try $((n + 1)) of $TRIES in ${wait}s" >&2
		sleep "$wait"
		n=$((n + 1)) wait=$((wait * 2))
	done
	echo "uploaded $key"
}

# remote_sha prints the sha256 a version-folder object was uploaded with,
# "" when the object isn't there.
remote_sha() {
	[ -n "${DRY_RUN:-}" ] && return 0
	aws_ s3api head-object --bucket "$BUCKET" --key "$1" \
		--query 'Metadata.sha256' --output text 2>/dev/null || true
}

tag="$(find "$SRC" -mindepth 1 -maxdepth 1 -type d -name 'v*' -exec basename {} \;)"
if [ -z "$tag" ] || [ "$(printf '%s\n' "$tag" | wc -l)" -ne 1 ]; then
	echo "publish-r2: expected exactly one version folder in $SRC" >&2
	exit 1
fi
[ -f "$SRC/version.json" ] || { echo "publish-r2: $SRC/version.json missing" >&2; exit 1; }
[ -f "$SRC/releases.json" ] || { echo "publish-r2: $SRC/releases.json missing" >&2; exit 1; }

# Published means version.json names the tag: then nothing is uploaded.
if [ -z "${DRY_RUN:-}" ] &&
	aws_ s3 cp "$DEST/version.json" - 2>/dev/null | grep -q "\"version\": *\"$tag\""; then
	echo "publish-r2: $tag is already published - refusing to overwrite" >&2
	exit 1
fi

echo "Publishing $tag to $DEST"
for f in "$SRC/$tag"/*; do
	key="$tag/$(basename "$f")"
	sum="$(sha256 "$f")"
	have="$(remote_sha "$key")"
	if [ "$have" = "$sum" ]; then
		echo "already there $key"
		continue
	fi
	if [ -n "$have" ]; then
		# Other content, or a file without a recorded sha256 ("None").
		echo "publish-r2: $key exists and may differ - a version folder never changes" >&2
		exit 1
	fi
	put "$f" "$key" --metadata "sha256=$sum" \
		--cache-control "public, max-age=31536000, immutable"
done
# cp per file, not sync --delete: against R2, sync uploaded
# latest/checksums.txt and then deleted it again (v0.8.1), which broke
# every install of latest. latest/ always holds the same file names, so
# nothing goes stale.
for f in "$SRC/latest"/*; do
	put "$f" "latest/$(basename "$f")" --cache-control "public, max-age=300"
done
put "$SRC/install.sh" install.sh \
	--content-type "text/plain; charset=utf-8" --cache-control "public, max-age=300"
put "$SRC/install.ps1" install.ps1 \
	--content-type "text/plain; charset=utf-8" --cache-control "public, max-age=300"
put "$SRC/releases.json" releases.json \
	--content-type "application/json" --cache-control "public, max-age=60"
put "$SRC/version.json" version.json \
	--content-type "application/json" --cache-control "public, max-age=60"
echo "Published $tag."
