# Raw data — 2026-10-16

Unedited `loadgen -json` output behind
[the Laravel baseline](../../2026-10-16-laravel-baseline.md) and
[the first Go proxy build](../../2026-10-16-go-v0.1-proxy.md). Kept so every
published number can be traced back and re-plotted.

## Environment

| | |
|---|---|
| Machine | Apple M3 Pro, 11 cores (5 performance + 6 efficiency), 18 GB RAM |
| OS | macOS 15.8.1 |
| Go | 1.27.2 (darwin/arm64) |
| Docker | Docker Desktop, engine 29.8.1, VM with 11 CPUs / 7.7 GB (Laravel runs only) |
| Laravel | PromptGate v1.0.0 production image: FrankenPHP (classic mode, no worker), PHP 8.3, `artisan optimize` |
| Go | PromptGate `go-source` after commit 667f255, `promptgate start`, native binary |
| Upstream | `bench/cmd/mockllm`, native on the host, 20 chunks, no simulated model latency |

Load generator, mock and gateway shared the same machine in every run, so
all figures are conservative. Laravel requests additionally cross Docker
Desktop's port forwarding (≈ 0.1–0.3 ms) — negligible next to its 24 ms.

## Runs

Each file is one 20-second closed-loop run after 20 warm-up requests.
`buffered` = normal JSON response, `stream` = `"stream": true` (SSE);
`c1` / `c16` = 1 or 16 concurrent clients. Request body:
`{"model":"…","messages":[{"role":"user","content":"hello"}]}`.

| directory | what |
|---|---|
| `direct-laravel-run/` | floor: straight to the mock, measured in the Laravel session |
| `laravel-shipped-defaults/` | Laravel with `.env.example` defaults (SQLite cache, gateway ceilings 1000/min token, 60/min IP) |
| `laravel-tuned/` | Laravel with Redis cache and gateway ceilings disabled — its best case |
| `direct-go-run/` | floor: straight to the mock, measured in the Go session |
| `go-v0.1-proxy/` | Go binary, passthrough key, no request logging yet |
| `direct-logging-run/` | floor: straight to the mock, measured in the logging session |
| `go-v0.1-logging/` | Go binary with the SQLite request log (usage + cost), after the writer optimisations |

Note: `laravel-shipped-defaults/stream-c1.json` and the c16 runs are dominated
by HTTP 429 (gateway ceiling) and HTTP 500 (`database is locked`); latency
fields only cover the successful requests.

## Fields

| field | unit | meaning |
|---|---|---|
| `requests`, `errors` | count | completed requests; errors = transport failures + HTTP ≥ 400 |
| `status` | map | HTTP status → count (`0` = transport error) |
| `elapsed_ns`, `rps` | ns, 1/s | wall time of the run, requests per second |
| `latency.*_ns` | ns | full request time (min, mean, p50, p90, p99, max), successful requests only |
| `ttfb.*_ns` | ns | time to the first response byte — first token when streaming |

## Reproduce

See [`bench/README.md`](../../../README.md). The Laravel stack was an isolated
Compose project (production image, `.env.example`, `OLLAMA_BASE_URL` pointing
at the mock, project + `ollama` credential + token created via `tinker`).
