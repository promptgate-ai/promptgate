#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Publishes a release's config schema to schema.promptgate.dev (the R2
# bucket promptgate-schema). Runs in the release workflow after
# publish-r2.sh.
#
#   scripts/publish-schema.sh sbom/promptgate.schema.json v0.13.0
#
#   <tag>/config.json   that release's schema - never changes
#   config.json         the latest release's (not for pre-releases)
#
# Environment: R2_ACCOUNT_ID, R2_SCHEMA_BUCKET, AWS_ACCESS_KEY_ID,
# AWS_SECRET_ACCESS_KEY. DRY_RUN=1 prints the commands; PUBLISH_TRIES and
# PUBLISH_PAUSE tune the retries (tools/releaselayout/schema_test.go runs
# it against a fake aws).
set -eu

SRC="$1"
TAG="$2"
: "${R2_ACCOUNT_ID:?R2_ACCOUNT_ID is required}"
: "${R2_SCHEMA_BUCKET:?R2_SCHEMA_BUCKET is required}"
ENDPOINT="https://$R2_ACCOUNT_ID.r2.cloudflarestorage.com"
DEST="s3://$R2_SCHEMA_BUCKET"
TRIES="${PUBLISH_TRIES:-5}"
PAUSE="${PUBLISH_PAUSE:-2}"
[ -f "$SRC" ] || { echo "publish-schema: $SRC missing" >&2; exit 1; }

export AWS_DEFAULT_REGION=auto
export AWS_REQUEST_CHECKSUM_CALCULATION=when_required
export AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
export AWS_RETRY_MODE=standard
export AWS_MAX_ATTEMPTS=5

aws_() {
	if [ -n "${DRY_RUN:-}" ]; then
		echo "aws $*"
	else
		aws --endpoint-url "$ENDPOINT" "$@"
	fi
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum <"$1" | cut -d' ' -f1
	else
		shasum -a 256 <"$1" | cut -d' ' -f1
	fi
}

# put uploads with retries and a growing pause: put <key> [cp options].
put() {
	key="$1"
	shift
	n=1 wait="$PAUSE"
	while ! aws_ s3 cp "$SRC" "$DEST/$key" --only-show-errors \
		--content-type "application/schema+json" "$@"; do
		if [ "$n" -ge "$TRIES" ]; then
			echo "publish-schema: $key failed $n times" >&2
			return 1
		fi
		echo "publish-schema: $key failed, try $((n + 1)) of $TRIES in ${wait}s" >&2
		sleep "$wait"
		n=$((n + 1)) wait=$((wait * 2))
	done
	echo "uploaded $key"
}

sum="$(sha256 "$SRC")"
have=""
[ -n "${DRY_RUN:-}" ] || have="$(aws_ s3api head-object --bucket "$R2_SCHEMA_BUCKET" --key "$TAG/config.json" \
	--query 'Metadata.sha256' --output text 2>/dev/null || true)"
if [ "$have" = "$sum" ]; then
	echo "already there $TAG/config.json"
elif [ -n "$have" ]; then
	echo "publish-schema: $TAG/config.json exists and may differ - a release's schema never changes" >&2
	exit 1
else
	put "$TAG/config.json" --metadata "sha256=$sum" --cache-control "public, max-age=31536000, immutable"
fi
case "$TAG" in
*-*) echo "pre-release: config.json stays at the latest release" ;;
*) put config.json --cache-control "public, max-age=300" ;;
esac
