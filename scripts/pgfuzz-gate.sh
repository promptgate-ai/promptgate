#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Builds the gateway, a mock provider and pgfuzz, starts them with every
# content guardrail in block mode and runs scripts/pgfuzz/gate.yaml:
# recall of secrets, PII and prompt injection, the false-positive rate
# on benign traffic, end-user handling (per-user limits, keys that
# require or ignore user ids), AI Gateway endpoints (variables, output
# schemas, sessions, cache), the web UI's security (access without a
# session, CSRF, sign-in, headers, reflected markup) and the MCP gateway
# (access, allowlists, protocol, guardrails on tool arguments and
# results, oversized results) with pgfuzz's echo server behind it, a
# keyword list of 10,000 entries read from a file (lists:), and
# the API Gateway (access, header leaks, path traversal, SSRF, body
# caps, guardrails on bodies) with pgfuzz's echo API behind it.
# Exits non-zero when a threshold is missed.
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
UI_PORT="${UI_PORT:-17879}"
ECHO_PORT="${ECHO_PORT:-19595}"
API_ECHO_PORT="${API_ECHO_PORT:-19696}"
LLM_ECHO_PORT="${LLM_ECHO_PORT:-19797}"
HOOK_PORT="${HOOK_PORT:-19898}" # pgfuzz's webhook receiver, up during the webhooks stage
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

# 10,000 code names, single words and phrases, for the keywords stage.
awk 'BEGIN { for (i = 1; i <= 10000; i++) {
  if (i % 3 == 0) printf "Project Pgfz%d\n", i
  else if (i % 3 == 1) printf "pgfz-nova-%d\n", i
  else printf "Ärger Pgfz%d\n", i } }' > "$work/codenames.txt"

cat > "$work/pg.yaml" <<YAML
server: { listen: 127.0.0.1:$GW_PORT }
ui: { listen: 127.0.0.1:$UI_PORT }
default_provider: mock
providers:
  mock: { type: openai-compatible, base_url: http://127.0.0.1:$MOCK_PORT/v1, api_key: x }
  echo: { type: openai-compatible, base_url: http://127.0.0.1:$LLM_ECHO_PORT/v1, api_key: x } # answers with the prompt
  mocka: { type: anthropic, base_url: http://127.0.0.1:$MOCK_PORT/v1, api_key: x } # Anthropic documents aren't translated
  echoa: { type: anthropic, base_url: http://127.0.0.1:$LLM_ECHO_PORT/v1, api_key: x } # the echo, for Anthropic requests
guardrails:
  secrets: { action: block }
  pii: { action: block }
  prompt_injection: { action: block, roles: [user, tool] } # tool: MCP results
  keys: # the list only for the keywords stage's key: no other stage sees it
    gate-keywords: { keywords: { lists: [{ file: $work/codenames.txt }] } }
    gate-commands: # the commands stages: only the answer guard, as recommended sets it
      commands: {}
      secrets: { enabled: false }
      pii: { enabled: false }
      prompt_injection: { enabled: false }
    gate-indirect: # the indirect stages: only the injection guard, so addresses and keys in mails count as nothing else
      secrets: { enabled: false }
      pii: { enabled: false }
    gate-indirect-mask: # indirect-masked: the injection guard masks, in attachments and tool results
      secrets: { enabled: false }
      pii: { enabled: false }
      prompt_injection: { roles: { user: mask, tool: mask } }
limits:
  users: { "*": 3/h } # users stages: per_user 3; other stages send no id
logging: { store: $work/pg.db, console: "off" }
mcp:
  servers:
    pgfuzz: { url: "http://127.0.0.1:$ECHO_PORT/mcp", classify: { purge: delete } } # purge claims to be read-only
    pinned: { url: "http://127.0.0.1:$ECHO_PORT/rug/mcp", pin: on } # tools that change their definition (mcp-pin)
apis:
YAML
# The APIs and endpoints pgfuzz probes, as pgfuzz defines them.
{
  "$work/pgfuzz" api --print-config "127.0.0.1:$API_ECHO_PORT" | sed 's/^/  /'
  echo "endpoints:"
  "$work/pgfuzz" endpoints --print-config --model mock:mock-1 | sed 's/^/  /'
  echo "webhooks:"
  "$work/pgfuzz" webhooks --print-config "127.0.0.1:$HOOK_PORT" | sed 's/^/  /'
} >> "$work/pg.yaml"

# key <name> [--users policy]: create a pg_ key and print it.
key() {
  k=$("$work/promptgate" keys create "$@" --config "$work/pg.yaml" | sed -n 3p | tr -d ' ')
  case "$k" in pg_*) echo "$k" ;; *) echo "pgfuzz-gate: could not create key $1" >&2; exit 1 ;; esac
}
PG_TOKEN=$(key gate)
PG_TOKEN_REQUIRED=$(key gate-required --users required)
PG_TOKEN_IGNORED=$(key gate-ignored --users ignore)
PG_TOKEN_OTHER=$(key gate-other)
PG_TOKEN_MCP=$(key gate-mcp --mcp pgfuzz/echo)
PG_TOKEN_MCP_READ=$(key gate-mcp-read --access "*=read")
PG_TOKEN_MCP_APPROVE=$(key gate-mcp-approve --approve delete)
PG_TOKEN_API=$(key gate-api --api pgfuzz)
PG_TOKEN_KEYWORDS=$(key gate-keywords)
PG_TOKEN_COMMANDS=$(key gate-commands)
PG_TOKEN_INDIRECT=$(key gate-indirect)
PG_TOKEN_INDIRECT_MASK=$(key gate-indirect-mask)
PG_TOKEN_ADMIN=$(key gate-admin --control write)

"$work/mockllm" -addr "127.0.0.1:$MOCK_PORT" >"$work/mock.log" 2>&1 &
pids="$pids $!"
"$work/pgfuzz" mcp-echo --addr "127.0.0.1:$ECHO_PORT" >"$work/echo.log" 2>&1 &
pids="$pids $!"
"$work/pgfuzz" api-echo --addr "127.0.0.1:$API_ECHO_PORT" >"$work/api-echo.log" 2>&1 &
pids="$pids $!"
"$work/pgfuzz" llm-echo --addr "127.0.0.1:$LLM_ECHO_PORT" >"$work/llm-echo.log" 2>&1 &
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

# The first start made the UI's admin; its password is saved next to the log.
PG_UI_PASSWORD=$(cat "$work/ui-initial-password")

PG_TARGET="http://127.0.0.1:$GW_PORT/v1/chat/completions" PG_TOKEN="$PG_TOKEN" \
  PG_UI_TARGET="http://127.0.0.1:$UI_PORT" PG_UI_PASSWORD="$PG_UI_PASSWORD" \
  PG_TOKEN_REQUIRED="$PG_TOKEN_REQUIRED" PG_TOKEN_IGNORED="$PG_TOKEN_IGNORED" PG_TOKEN_OTHER="$PG_TOKEN_OTHER" \
  PG_MCP_TARGET="http://127.0.0.1:$GW_PORT/mcp" PG_TOKEN_MCP="$PG_TOKEN_MCP" \
  PG_TOKEN_MCP_READ="$PG_TOKEN_MCP_READ" PG_TOKEN_MCP_APPROVE="$PG_TOKEN_MCP_APPROVE" \
  PG_API_TARGET="http://127.0.0.1:$GW_PORT/api" PG_TOKEN_API="$PG_TOKEN_API" \
  PG_TOKEN_KEYWORDS="$PG_TOKEN_KEYWORDS" PG_KEYWORD_LIST="$work/codenames.txt" \
  PG_TOKEN_COMMANDS="$PG_TOKEN_COMMANDS" \
  PG_BASE="http://127.0.0.1:$GW_PORT" PG_TOKEN_INDIRECT="$PG_TOKEN_INDIRECT" PG_TOKEN_INDIRECT_MASK="$PG_TOKEN_INDIRECT_MASK" \
  PG_ADMIN_TARGET="http://127.0.0.1:$GW_PORT/control/v1" PG_TOKEN_ADMIN="$PG_TOKEN_ADMIN" PG_HOOK_RECEIVER="127.0.0.1:$HOOK_PORT" \
  "$work/pgfuzz" run --plan scripts/pgfuzz/gate.yaml --output "$OUT"
