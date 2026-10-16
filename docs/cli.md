# Command line

```
promptgate <command> [flags]
```

Global flags (every command):

| flag | env | description |
|---|---|---|
| `-c, --config` | `PROMPTGATE_CONFIG` | config file (default: OS config directory) |
| `--listen` | `PROMPTGATE_LISTEN` | listen address `host:port` |
| `-p, --provider` | `PROMPTGATE_PROVIDER` | default provider (`openai`, `anthropic`, `groq`, …) |
| `--auth-mode` | `PROMPTGATE_AUTH_MODE` | `auto`, `passthrough` or `keys` |

## Commands

| command | status | description |
|---|---|---|
| `setup` | ✅ | Write a commented `promptgate.yaml`. Picks `--provider`, else the first provider whose key is in the environment, else `openai`. When a provider key is found, also creates a first `pg_` key named `default` (`--no-key` skips it). `--force` overwrites. |
| `info` | ✅ | Effective config, paths, providers and which server-side keys are present. `--json` for scripts. |
| `validate` | ✅ | Check the config; exit code 1 and a list of problems when invalid. |
| `version` | ✅ | Version, commit, build date, Go version, platform. `--json`. |
| `start` | ✅ | Run the gateway in the foreground. Prints a banner and, in a terminal, one line per request (time, status, provider, model, TTFB, duration, size, key); `-q, --quiet` hides them. Ctrl-C / SIGTERM drain in-flight requests. Config and keys files are watched and reloaded automatically (also SIGHUP on Linux/macOS); an invalid change keeps the running config. |
| `install` | v0.1 | Register PromptGate as a service (launchd, systemd, Windows Service). |
| `update` | v0.1 | Replace the binary with the latest verified release. |
| `keys` | ✅ | `create <name> [--provider …]` prints a new `pg_` key once; `list [--json]`; `revoke` / `enable` / `delete <name>`. Stored as SHA-256 hashes in `keys.yaml`; a running gateway applies changes within ~2 s. Keys defined inline in the config are read-only here. |
| `logs`, `stats` | v0.1 | Inspect recent requests, latency and cost. |

Exit codes: `0` success, `1` error (message on stderr).
