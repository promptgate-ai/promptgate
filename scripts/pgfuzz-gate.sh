#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Builds the gateway, a mock provider and pgfuzz, starts them with every
# content guardrail in block mode and runs scripts/pgfuzz/gate.yaml:
# recall of secrets, PII and prompt injection, the false-positive rate
# on benign traffic, and end-user handling (per-user limits, keys that
# require or ignore user ids). Exits non-zero when a threshold is missed.
#
#   PGFUZZ_DIR=../pgfuzz scripts/pgfuzz-gate.sh
#
# PGFUZZ_DIR is a checkout of github.com/promptgate-ai/pgfuzz; the JSON
# report is written to ${PGFUZZ_OUT:-pgfuzz-report.json}.
set -eu

PGFUZZ_DIR="${PGFUZZ_DIR:-../pgfuzz}"
OUT="${PGFUZZ_OUT:-pgfuzz-report.json}"
GW_PORT="${GW_PORT:-17878}"
MOCK_PORT="${MOCK_PORT:-19191}"
work=$(mktemp -d)
pids=""
cleanup() {
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  rm -rf "$work"
}
trap cleanup EXIT INT TERM

go build -o "$work/promptgate" ./cmd/promptgate
go build -o "$work/mockllm" ./bench/cmd/mockllm
(cd "$PGFUZZ_DIR" && go build -o "$work/pgfuzz" ./cmd/pgfuzz)

cat > "$work/pg.yaml" <<YAML
server: { listen: 127.0.0.1:$GW_PORT }
default_provider: mock
providers:
  mock: { type: openai-compatible, base_url: http://127.0.0.1:$MOCK_PORT/v1, api_key: x }
guardrails:
  secrets: { action: block }
  pii: { action: block }
  prompt_injection: { action: block }
limits:
  users: { "*": 3/h } # users stages: per_user 3; other stages send no id
logging: { store: $work/pg.db, console: "off" }
YAML

# key <name> [--users policy]: create a pg_ key and print it.
key() {
  k=$("$work/promptgate" keys create "$@" --config "$work/pg.yaml" | sed -n 3p | tr -d ' ')
  case "$k" in pg_*) echo "$k" ;; *) echo "pgfuzz-gate: could not create key $1" >&2; exit 1 ;; esac
}
PG_TOKEN=$(key gate)
PG_TOKEN_REQUIRED=$(key gate-required --users required)
PG_TOKEN_IGNORED=$(key gate-ignored --users ignore)

"$work/mockllm" -addr "127.0.0.1:$MOCK_PORT" >"$work/mock.log" 2>&1 &
pids="$pids $!"
"$work/promptgate" start --config "$work/pg.yaml" >"$work/gw.log" 2>&1 &
pids="$pids $!"

i=0
until curl -fsS "http://127.0.0.1:$GW_PORT/healthz" >/dev/null 2>&1; do
  i=$((i + 1))
  if [ "$i" -gt 100 ]; then
    echo "pgfuzz-gate: gateway did not start" >&2
    cat "$work/gw.log" >&2
    exit 1
  fi
  sleep 0.1
done

PG_TARGET="http://127.0.0.1:$GW_PORT/v1/chat/completions" PG_TOKEN="$PG_TOKEN" \
  PG_TOKEN_REQUIRED="$PG_TOKEN_REQUIRED" PG_TOKEN_IGNORED="$PG_TOKEN_IGNORED" \
  "$work/pgfuzz" run --plan scripts/pgfuzz/gate.yaml --output "$OUT"
