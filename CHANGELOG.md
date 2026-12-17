# Changelog

All notable changes to PromptGate are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- MCP tool pinning: every tool is pinned with a hash of its definition
  the first time the gateway lists it. A server that later changes a
  tool's description, schemas or annotations ("rug pull") is reported
  with a warning and an `mcp.tool_changed` event; with
  `mcp.servers.<name>.pin: on` the tool is also withheld and its calls
  refused until `promptgate mcp accept <server>/<tool>`. `mcp pins`
  shows the pins and the changes side by side, `mcp unpin` starts over;
  the web UI's server page shows the change as a diff with an Accept
  button; accepts are in the audit trail. pgfuzz stage `mcp-pin` checks it
  ([tool pinning](docs/mcp-servers.md#tool-pinning)).
- A JSON Schema of the config file: `promptgate config schema` prints
  it, every release publishes it at `schema.promptgate.dev/config.json`
  (and `schema.promptgate.dev/<tag>/config.json`; signed with the
  binaries in `checksums.txt`). Editors with yaml-language-server complete and check
  promptgate.yaml with it. It is built from the types the loader decodes
  into and the registered guardrails - unknown keys, guardrail settings
  and actions are refused as `promptgate validate` refuses them - and
  its descriptions are the code's doc comments
  ([editor support](docs/configuration.md#editor-support)).

### Changed

- `promptgate setup` ends its next steps with where the other settings
  are: `promptgate config set`, or the
  [config generator](https://config.promptgate.dev) in the browser.
- Publishing a release retries every upload to install.promptgate.dev
  and can be resumed: a re-run of the release job builds the same files
  and uploads only what is missing ([releasing](docs/releasing.md)).

## [0.12.3] - 2026-12-07

The release that goes public. PromptGate's repositories, pgfuzz and the
container image are open, and every way to install it works without a
GitHub account: the short `curl -fsSL https://promptgate.sh | sh`,
Linux packages straight from install.promptgate.dev, Homebrew and the
image. Releases now carry their own notes for promptgate.dev, so the
site shows a new version without a deploy. Nothing changes on the
request path ([release run](bench/results/2026-12-07-go-v0.12.3-release.md)).

### Added

- Every release publishes `releases.json` next to `version.json` on
  install.promptgate.dev, and `version.json` carries a one-line
  `headline`: both from `docs/releases.yaml`, so promptgate.dev shows a
  new release without a deploy of its own
  ([releasing](docs/releasing.md)).
- The `.deb`, `.rpm` and `.apk` packages are published on
  install.promptgate.dev too, in the version folder and in `latest/`
  under names without the version (`promptgate_amd64.deb`,
  `promptgate.x86_64.rpm`, `promptgate_x86_64.apk`), so they install
  without GitHub; the docs name the command for each package manager
  ([install](docs/install.md#linux-packages)).
- `promptgate.sh`, the short install address:
  `curl -fsSL https://promptgate.sh | sh` and
  `irm https://promptgate.sh/ps1 | iex` serve the same scripts as
  install.promptgate.dev, which stays the home of every release
  ([install](docs/install.md)).

### Changed

- The container image is labelled with its source repository
  (`org.opencontainers.image.source`) and a description, so
  ghcr.io/promptgate-ai/promptgate links to this repository.

### Fixed

- The container image creates `/data`, the request log's directory, for
  its owner only (0700). Before, it was 0755 and PromptGate warned at
  every start that other users could list it. A named volume made by an
  earlier image keeps its mode until you change it:
  `docker run --rm -u 0 -v <volume>:/data busybox chmod 700 /data`.

## Earlier releases

- [0.12.x](docs/changelog/0.12.md) — agent permissions: read, write or full per MCP server, tool and API; approvals through MCP elicitation; 0.12.1 tool search, OAuth renewal across processes; 0.12.2 own PDF reader, SBOM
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

[Unreleased]: https://github.com/promptgate-ai/promptgate/compare/v0.12.3...HEAD
[0.12.3]: https://github.com/promptgate-ai/promptgate/compare/v0.12.2...v0.12.3
[0.12.2]: https://github.com/promptgate-ai/promptgate/compare/v0.12.1...v0.12.2
[0.12.1]: https://github.com/promptgate-ai/promptgate/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/promptgate-ai/promptgate/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/promptgate-ai/promptgate/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/promptgate-ai/promptgate/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/promptgate-ai/promptgate/compare/v0.9.2...v0.10.0
[0.9.2]: https://github.com/promptgate-ai/promptgate/compare/v0.9.1...v0.9.2
[0.9.1]: https://github.com/promptgate-ai/promptgate/compare/v0.9.0...v0.9.1
[0.9.0]: https://github.com/promptgate-ai/promptgate/compare/v0.8.1...v0.9.0
