# Configuration

PromptGate reads one YAML file, `promptgate.yaml`. Without a file it runs on
built-in defaults; `promptgate setup` writes a commented starting point.

## Precedence

Every setting resolves in this order — the first one that is set wins:

1. command-line flag (`--listen`, `--provider`, `--auth-mode`, `--config`)
2. environment variable (`PROMPTGATE_LISTEN`, `PROMPTGATE_PROVIDER`,
   `PROMPTGATE_AUTH_MODE`, `PROMPTGATE_CONFIG`, `PROMPTGATE_DATA_DIR`)
3. the config file
4. the built-in default

`promptgate info` prints the effective values; `promptgate validate` checks
the file. Unknown keys are errors, so typos never fall back silently.

## Locations

| OS | config file | data directory |
|---|---|---|
| Linux, macOS | `$XDG_CONFIG_HOME/promptgate/promptgate.yaml` (default `~/.config/…`) | `$XDG_DATA_HOME/promptgate` (default `~/.local/share/…`) |
| Windows | `%APPDATA%\promptgate\promptgate.yaml` | `%LOCALAPPDATA%\promptgate` |

## Reference

| key | default | description |
|---|---|---|
| `version` | `1` | schema version |
| `server.listen` | `127.0.0.1:7878` | listen address; `0.0.0.0:7878` accepts remote clients |
| `server.read_header_timeout` | `10s` | max time for a client to send request headers |
| `server.shutdown_timeout` | `30s` | grace period for in-flight requests on shutdown |
| `server.max_body_bytes` | `33554432` (32 MiB) | maximum request body size |
| `auth.mode` | `auto` | `auto`, `passthrough` or `keys` — see below |
| `auth.keys_file` | `default` | file of `pg_` keys managed by `promptgate keys`; `default` = `keys.yaml` next to the config |
| `keys` | `[]` | inline `pg_` keys: `name`, `hash` (`sha256:…`), optional `providers`, `disabled` |
| `default_provider` | `openai` | provider used when the request doesn't pick one |
| `providers.<name>` | built-in presets | override or add upstreams — see below |
| `logging.store` | `default` | SQLite file; `default` = data directory |
| `logging.bodies` | `false` | also store request and response bodies |
| `logging.retention` | `7d` | how long log rows are kept |
| `logging.console` | `auto` | one line per request on stdout: `auto` (only in a terminal — services stay quiet), `on`, `off`; env `PROMPTGATE_CONSOLE`, flag `--quiet` |

Durations accept Go notation (`250ms`, `30s`, `2h`) and whole days (`7d`).

## Auth modes

| mode | request with provider key | request with `pg_` key | request without key |
|---|---|---|---|
| `auto` | passed through | uses the server-side provider key | 401 |
| `passthrough` | passed through | 401 | 401 |
| `keys` | 401 | uses the server-side provider key | 401 |

Server-side provider keys are never used without a valid `pg_` key.

## Providers

Built-in presets: `openai`, `anthropic`, `gemini`, `groq`, `mistral`,
`together`, `deepseek`, `openrouter`, `xai`, `ollama`. Each reads its
server-side key from the usual variable (`OPENAI_API_KEY`, …) and can be
selected with `--provider` without any config.

```yaml
providers:
  openai:                           # override fields of a preset
    base_url: https://proxy.corp.example/v1
    headers:
      OpenAI-Organization: org-123
  work:                             # a second account based on a preset
    preset: anthropic
    api_key: ${ANTHROPIC_WORK_KEY}
  vllm:                             # any OpenAI-compatible server
    type: openai-compatible
    base_url: http://gpu-box:8000/v1
    timeout: 2m
```

| field | description |
|---|---|
| `preset` | catalogue entry to inherit from (defaults to the entry's own name) |
| `type` | `openai`, `anthropic` or `openai-compatible` |
| `base_url` | API root including the version path |
| `api_key` | server-side key, usually `${ENV_VAR}` |
| `headers` | extra headers sent upstream |
| `timeout` | max duration of one upstream call (default `10m`) |

## Environment references

Values may reference environment variables, so secrets stay out of the file:
`${NAME}`, `${NAME:-fallback}`; `$$` is a literal `$`. References are
expanded inside values only — a variable can never change the file structure.
