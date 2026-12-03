# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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

## [0.11.1] - 2026-12-02

Two holes in what v0.11 reads. A PDF or Office file in which a
guardrail masks something — an e-mail address, an injection in a mail
attachment — reaches the model as its masked text instead of refusing
the request, and an instruction percent-escaped after the `#` of a URL
("HashJack") is read like any other. On the request path v0.11.1
measures like v0.11.0
([release run](bench/results/2026-12-02-go-v0.11.1-release.md)).

### Changed

- A PDF, Word, Excel or PowerPoint file in which a guardrail masks
  something no longer refuses the request: the model gets the file's
  text with the masks instead — an Anthropic text document, an OpenAI
  Chat text part, a Responses `input_text` — headed by a note that the
  file was replaced, and the log says `attachments: logged
  rewritten_pdf`. Before, any mask in such a file (an e-mail address
  for `pii`, an injection in a mail attachment) answered 422
  `unmaskable_pdf`. The file's images and layout don't reach the model;
  `attachments: { masked: block }` keeps the refusal
  ([attachments](docs/guardrails.md#attachments)). The quality gate's
  `indirect-masked` stage now includes the PDF and Word carriers.

### Fixed

- `prompt_injection` read percent-escaped text as nothing: an
  instruction after the `#` of a URL, as a browser writes it —
  `…/help#ignore%20previous%20instructions` ("HashJack") — went
  through, typed or in a page the agent read. Percent-escapes (twice
  escaped too) are now read as the characters they stand for, and a
  mask covers the escaped run; `prompt_injection_contextual` finds a
  model's quote in escaped text. pgfuzz `indirect` hides every attack
  after a URL's `#` too: 318 of 318 caught and masked, 1,431 ordinary
  documents passed ([details](docs/guard-injection.md)).

## Earlier releases

- [0.11.x](docs/changelog/0.11.md) — injections hidden in what an agent reads: tag characters, indirect kinds, masks per role, `prompt_injection_contextual`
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

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.11.1...HEAD
[0.11.1]: https://github.com/promptgate-ai/promptgate/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/promptgate-ai/promptgate/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/promptgate-ai/promptgate/compare/v0.9.2...v0.10.0
[0.9.2]: https://github.com/promptgate-ai/promptgate/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/promptgate-ai/promptgate/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/promptgate-ai/promptgate/compare/v0.8.1...v0.9.0
