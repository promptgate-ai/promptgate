# Management API

PromptGate's own state over plain HTTP and JSON — for scripts, CI jobs
and dashboards that don't speak MCP. It serves the same tools as the
[MCP control tools](mcp-control.md), with the same rule: only a `pg_` key
with `control: read` (or `write`) gets in.

## What the Management API can do

| resource | what it answers | parameters |
|---|---|---|
| `GET /control/v1` | the resources with their paths | — |
| `stats` | requests, errors, p50/p95 latency, tokens, cost | `since` (`1h`, `24h` default, `7d`), `by` (`provider`, `model`, `key`, `endpoint`, `server`, `tool`, `api`, `method`), `surface` (`ai`, `mcp`, `api`) |
| `logs` | recent requests, newest first, in pages | `limit` (≤ 100), `before`, `since`, `provider`, `model`, `key`, `endpoint`, `status` (`429`, `5xx`), `surface` |
| `budgets` | spend against every budget, today and this month | — |
| `anomalies` | endpoint anomalies the gateway recorded | `since` (default `24h`) |
| `config` | the running config without secrets: providers (whether a key is set, never the key), aliases, MCP servers, limits, budgets, guardrails, mounts | — |
| `endpoints` | AI Gateway endpoints with model, input, version, state | — |
| `keys` | keys with their restrictions — never secrets or hashes | — |
| `apis` | the [API Gateway](api-gateway.md)'s APIs — never header values | — |
| `oauth-connections` | [OAuth connections](oauth.md): state, expiry, why a reconnect is needed — never tokens | — |

Every new read tool of the control plane shows up here too; `GET
/control/v1` lists what this version has. Writing through the API
(create a key, set a limit) comes next, with an OpenAPI description.

Everything in one config:

```yaml
surfaces:
  management:
    mount: /control                  # default; the API is at /control/v1
keys:
  - name: dashboard
    hash: sha256:…
    control: read                    # none (default) | read | write
```

## Calling it

```bash
promptgate keys create dashboard --control read      # prints the pg_ key once
export PG_KEY=pg_…

curl -s -H "Authorization: Bearer $PG_KEY" http://127.0.0.1:7878/control/v1/stats?since=7d\&by=model
curl -s -H "Authorization: Bearer $PG_KEY" "http://127.0.0.1:7878/control/v1/logs?status=5xx&limit=50"
```

Answers are JSON objects, never cached (`Cache-Control: no-store`). A
parameter the resource doesn't know, or one given twice, is refused
rather than ignored — a typo never returns unfiltered data.

### Pages

`logs` returns at most `limit` requests (20 by default, 100 at most).
When there may be more, the answer carries `next_before`; pass it as
`before` for the next page:

```bash
curl -s -H "Authorization: Bearer $PG_KEY" "http://127.0.0.1:7878/control/v1/logs?limit=100&before=48211"
```

### Errors

One shape for every error:

```json
{"error": {"type": "invalid_request", "message": "since: \"soon\" is not a duration like 1h or 7d"}}
```

| status | type | when |
|---|---|---|
| 400 | `invalid_request` | a parameter is unknown, repeated or has the wrong form |
| 401 | `unauthorized` | no `pg_` key, or an unknown one (provider keys never open the API) |
| 403 | `forbidden` | the key has no `control` access |
| 404 | `not_found` | no such resource (write tools aren't resources) |
| 405 | `method_not_allowed` | anything but `GET` / `HEAD` |
| 409 | `unavailable` | the resource reads the request log and `logging.store` is `off` |
| 500 | `internal` | the gateway couldn't answer |

## Security

- The API is on the gateway's port and answers nothing without a key
  that has `control` access; keys without it get `403`, so creating keys
  for apps never opens it.
- `control: read` can't change anything. Give dashboards `read`; keep
  `write` for the few automations that need it.
- Nothing it returns contains a secret: provider keys, `pg_` keys, key
  hashes, header values and OAuth tokens are never in an answer.
- Reads aren't written to the request log or the audit trail; changes
  will be, like every change from the web UI and the CLI.
