# PromptGate

**The self-hosted AI gateway as a single binary.** One OpenAI- and
Anthropic-compatible endpoint in front of every provider — routing, keys,
budgets, guardrails and logs, with sub-millisecond overhead.

> **Status: early development.** The previous Laravel implementation (v1.x)
> lives on as a functional reference at
> [promptgate-ai/promptgate-laravel](https://github.com/promptgate-ai/promptgate-laravel).

## Planned quick start

```bash
brew install promptgate-ai/tap/promptgate     # or: curl -fsSL https://install.promptgate.dev | sh
promptgate setup
promptgate start
export OPENAI_BASE_URL=http://127.0.0.1:7878/v1
```

## Repository layout

| path | contents |
|---|---|
| `cmd/promptgate/` | Binary entrypoint |
| `internal/cli/` | Commands (`setup`, `info`, `validate`, `version`, …) |
| `internal/config/` | YAML schema, defaults, precedence, validation |
| `internal/paths/` | Per-OS config and data locations |
| `internal/provider/catalog/` | Provider presets and resolution |
| `docs/` | [Configuration](docs/configuration.md) and [CLI](docs/cli.md) reference |
| `bench/` | Mock provider, load generator and recorded benchmark results |

## License

Business Source License 1.1 — see [LICENSE](LICENSE). Converts to the Apache
License 2.0 four years after each release.

Copyright © 2026 Akyros Labs LLC. All rights reserved.
