# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Tool search: with `mcp.tool_search: on` (or `auto`, above 40 tools)
  agents list two tools instead of every tool —
  `promptgate__find_tools` finds the tools the key may use by name and
  description, `promptgate__call_tool` calls one through every check a
  direct call meets (allowlists, access levels, approvals, guardrails,
  limits). Ten servers of twenty tools: 27,961 bytes of definitions in
  every prompt become 813 ([tool search](docs/mcp.md#tool-search)).

### Fixed

- OAuth: the gateway and a CLI command (`oauth refresh`, `apis call`,
  `mcp call`) could renew the same connection at once and use one
  refresh token twice — which providers that rotate refresh tokens
  treat as theft, revoking the connection. A renewal now takes a lease
  in the request log (schema v20); a process that finds one waits for
  the other's token, and a refused refresh token whose connection
  another process renewed meanwhile takes that token instead of asking
  for a reconnect. A renewed token that can't be stored is tried again
  ([tokens over time](docs/oauth.md#tokens-over-time)).

## [0.12.0] - 2026-12-03

What an agent may do, not only what it may reach. A key's access level
— read, write or full — per MCP server, tool and API keeps an agent
that should only look things up from merging, deleting or sending,
whatever a poisoned page tells it; the tools above its level aren't
even listed. Calls that delete (or write) can wait for a person's yes,
asked in the agent's own client through MCP elicitation, in the
stateless 2026-07-28 protocol and in sessions alike. A new pgfuzz stage
checks both from the outside on every build. On the request path v0.12
measures like v0.11.1; checking an access level costs nothing
measurable ([release run](bench/results/2026-12-03-go-v0.12.0-release.md)).

### Added

- Agent permissions: a key's `access` says what it may do — `read`,
  `write` or `full` (delete too, the default) — per MCP server
  (`mcp:github`), single tool (`mcp:github/merge_pull_request`), API
  (`api:crm`) and for everything else (`"*"`). MCP tools are classified
  from their annotations (`readOnlyHint`, `destructiveHint`; none counts
  as delete), API calls from their method; `classify` on a server or an
  API overrides both — a search sent as POST reads. Tools above the
  key's level are left out of `tools/list`; a call anyway is refused
  (MCP error `-32028`, API 403) before it reaches the server, logged as
  `access: blocked delete`. In the config, `promptgate keys create
  --access`, the web UI's key form and `key_create`
  ([agent permissions](docs/agent-permissions.md)).
- Approvals: a key's `approve: delete` (or `write`) holds such MCP
  tool calls until a person says yes. PromptGate asks through the
  agent's own client — a 2026-07-28 `input_required` result with an
  `elicitation/create` form — and passes the call on only after accept;
  a decline is a tool error and never reaches the server. The question
  is sealed to the key, the tool and its arguments, opens once and
  expires after 10 minutes; a server's own round trips after a yes keep
  it. Answers go into the audit trail (`tool.approved`,
  `tool.declined`). Agents in a 2025-06-18 or 2025-11-25 session are
  asked on the call's event stream instead, and PromptGate waits up to
  10 minutes for the answer. Clients without elicitation get such calls
  refused (`-32021`) ([approvals](docs/agent-permissions.md#approvals)).
- Quality gate: `mcp-permissions` — a read-only key lists and reaches
  only tools that read (a tool whose annotations claim read-only is
  classified by the config), and calls held for approval reach the
  server only after a yes: not unasked, not with a tampered state, not
  twice for one yes, not for other arguments, not after a decline, in
  both protocol eras; 35 stages ([quality gate](docs/quality-gate.md)).

## Earlier releases

- [0.11.x](docs/changelog/0.11.md) — injections hidden in what an agent reads: tag characters, indirect kinds, masks per role, `prompt_injection_contextual`; 0.11.1 PDF and Office files masked as text, HashJack
- [0.10.x](docs/changelog/0.10.md) — the Management API, OpenTelemetry, encrypted request content, the `commands` guard, `model check`
- [0.9.x](docs/changelog/0.9.md) — operations: audit chain, webhooks, first-run wizard, guardrail lists; 0.9.1–0.9.2 a shorter first start, pause and resume, Kimi
- [0.8.x](docs/changelog/0.8.md) — the API Gateway and OAuth connections; 0.8.1 Claude subscriptions through passthrough
- [0.7.x](docs/changelog/0.7.md) — the MCP gateway
- [0.6.x](docs/changelog/0.6.md)
- [0.5.x](docs/changelog/0.5.md)
- [0.4.x](docs/changelog/0.4.md)
- [0.3.x](docs/changelog/0.3.md)
- [0.2.x](docs/changelog/0.2.md)
- [0.1.x](docs/changelog/0.1.md)

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/promptgate-ai/promptgate/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/promptgate-ai/promptgate/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/promptgate-ai/promptgate/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/promptgate-ai/promptgate/compare/v0.9.2...v0.10.0
[0.9.2]: https://github.com/promptgate-ai/promptgate/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/promptgate-ai/promptgate/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/promptgate-ai/promptgate/compare/v0.8.1...v0.9.0
