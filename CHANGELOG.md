# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Changed

- PDFs are read by PromptGate's own reader instead of
  `github.com/ledongthuc/pdf`: one dependency fewer, and the limits are
  checked inside the reader. A PDF whose streams inflate past 16 MB (64
  MB per file) is refused at once — before, a 762 KB file that inflated
  to 512 MB made the library allocate 2.6 GB and keep reading past the
  5-second timeout, holding one of the PDF slots. The reader also reads
  what the library couldn't: words it glued together (LaTeX, Word),
  files with broken cross-reference tables, LZW streams, PDFs with
  object streams it missed. 2.7 times faster (0.11 ms for 10 pages),
  with a quarter of the memory
  ([attachments](docs/guardrails.md#attachments)).

### Added

- A software bill of materials with every release:
  `promptgate.cdx.json` (CycloneDX 1.6) next to the binaries on
  install.promptgate.dev and in the release, listed in `checksums.txt`
  so the release signature covers it. Every Go module the binaries link
  with its version, SPDX license, the SHA-256 of its source archive and
  the platforms it is linked on, the Go version, and the embedded data
  and fonts. Written by `tools/gensbom` — no extra tool in the build —
  from the same module list as `THIRD_PARTY_NOTICES.md`; CI fails when a
  new dependency's license isn't recognised
  ([direct download](docs/install.md#direct-download)).

## [0.12.1] - 2026-12-03

Fewer tokens for agents with many tools, and OAuth connections that
survive two processes. With `mcp.tool_search`, agents list two tools —
find and call — instead of hundreds of definitions in every prompt,
and every check of a direct call still applies. The gateway and a CLI
command no longer renew one OAuth connection at the same time, which
made providers that rotate refresh tokens end it. On the request path
v0.12.1 measures like v0.12.0
([release run](bench/results/2026-12-03-go-v0.12.1-release.md)).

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

## Earlier releases

- [0.12.x](docs/changelog/0.12.md) — agent permissions: read, write or full per MCP server, tool and API; approvals through MCP elicitation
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

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.12.1...HEAD
[0.12.1]: https://github.com/promptgate-ai/promptgate/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/promptgate-ai/promptgate/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/promptgate-ai/promptgate/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/promptgate-ai/promptgate/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/promptgate-ai/promptgate/compare/v0.9.2...v0.10.0
[0.9.2]: https://github.com/promptgate-ai/promptgate/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/promptgate-ai/promptgate/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/promptgate-ai/promptgate/compare/v0.8.1...v0.9.0
