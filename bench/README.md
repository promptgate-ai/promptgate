# Benchmarks

Tooling to measure what PromptGate adds on top of the upstream provider.

| tool | purpose |
|---|---|
| `cmd/mockllm` | Deterministic mock provider (OpenAI Chat + Anthropic Messages, buffered and streamed). Responses are pre-rendered, so the mock itself costs microseconds. |
| `cmd/mockmcp` | Deterministic MCP server (protocol 2026-07-28, stateless): every path is a server with `-tools` tools; `tools/call` answers at once. The upstream for MCP gateway runs. |
| `cmd/loadgen` | Closed-loop load generator. Reports latency and time-to-first-byte percentiles (p50/p90/p99) as text or JSON. |

## Measure overhead

```bash
go build -o bin/ ./bench/cmd/...

# 1. Upstream
bin/mockllm -addr 127.0.0.1:9090 -chunks 20

# 2. Floor: straight to the mock
bin/loadgen -url http://127.0.0.1:9090/v1/chat/completions \
  -body '{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}' -c 1 -d 20s

# 3. Through the gateway under test (same body, same concurrency)
bin/loadgen -url http://127.0.0.1:<port>/v1/chat/completions \
  -H 'Authorization: Bearer <key>' \
  -body '{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}' -c 1 -d 20s
```

Overhead = (3) − (2). Add `"stream":true` to the body for streaming runs and
compare the `ttfb` row — that is the time to the first token.

Useful mock flags: `-ttft 300ms` simulates model latency, `-chunk-delay 10ms`
spaces out streamed chunks.

## Results

Recorded runs live in [`results/`](results/). The Laravel v1.0.0 baseline is
[`results/2026-10-16-laravel-baseline.md`](results/2026-10-16-laravel-baseline.md).
