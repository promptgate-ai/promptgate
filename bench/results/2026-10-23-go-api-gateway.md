# Go core — API Gateway overhead (2026-10-23)

The API Gateway of the coming v0.8 (development build, `-trimpath -s -w`):
the mock provider (`bench/cmd/mockllm`) called directly and as an HTTP
API behind `/api/<name>/…` — once plain (header policy with a
`{{ key }}` placeholder, the request log), once with secrets, PII and
prompt-injection guardrails reading the JSON bodies both ways. Config,
script and output: [raw/2026-10-23-api](raw/2026-10-23-api/).

**The machine was busy** (load average 13–18 from unrelated projects);
the in-process benchmarks below are steadier than the load runs.

## Load (loadgen, 15 s per run, same machine)

| | c | round 1 rps | round 2 rps | p50 | p99 |
|---|---|---|---|---|---|
| direct to the mock | 1 | 3,295 | 3,951 | 0.13–0.18 ms | 1.6 ms |
| through `/api/plain` | 1 | 1,555 | 1,296 | 0.37–0.42 ms | 3.0–5.5 ms |
| through `/api/guarded` | 1 | 893 | 1,096 | 0.52–0.75 ms | 4.9–5.6 ms |
| direct to the mock | 16 | 15,965 | 18,089 | 0.62–0.73 ms | 5.0 ms |
| through `/api/plain` | 16 | 5,643 | 7,656 | 1.32–2.06 ms | 13.6–13.8 ms |
| through `/api/guarded` | 16 | 5,854 | 5,243 | 1.89 ms | 16–22 ms |

A plain API call costs 0.24 ms at the median over calling the API
directly (target 0.3 ms) — the MCP tool call costs 0.2 ms, the model
proxy 0.19 ms. Reading both bodies with three guards adds another
0.15–0.35 ms. All 438,777 calls were logged.

## In process (`go test -bench APICall ./internal/apigw`)

| | ns/op | B/op | allocs/op |
|---|---|---|---|
| upstream directly (loopback round trip) | 117,000–153,000 | 7,400 | 84 |
| through the gateway | 144,000–190,000 | 17,400 | 144 |
| through the gateway, guarded | 185,000–196,000 | 23,900 | 254 |

Before this run the streamed answer's 32 KiB copy buffer was allocated
per call (52 KB/op); it is pooled now.
