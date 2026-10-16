# Baseline — Laravel v1.0.0 (2026-10-16)

Reference numbers for the Go rewrite. Every future release is measured
with the same harness and compared against this file.

## Setup

| | |
|---|---|
| Host | Apple M3 Pro (11 cores, 18 GB), macOS 15.8.1, Docker Desktop 29.8.1 |
| Gateway | `promptgate` v1.0.0 production image (FrankenPHP, classic mode, `artisan optimize`) |
| Surface | AI Wrapper — `POST /api/{project}/v1/chat/completions`, model `ollama:mock-1` |
| Upstream | `bench/cmd/mockllm` on the host, 20 chunks, zero simulated model latency |
| Load | `bench/cmd/loadgen`, closed loop, 20 s per run, 20 warm-up requests |

Overhead = gateway latency − direct-to-mock latency at the same concurrency.

## Results

### Direct to mock (floor)

| mode | c | rps | p50 | p90 | p99 |
|---|---|---|---|---|---|
| buffered | 1 | 8,384 | 0.11 ms | 0.16 ms | 0.23 ms |
| buffered | 16 | 51,896 | 0.25 ms | 0.51 ms | 1.32 ms |
| stream | 1 | 4,120 | 0.24 ms | 0.32 ms | 0.43 ms |
| stream | 16 | 22,518 | 0.52 ms | 1.06 ms | 4.59 ms |

### Laravel, shipped defaults (`.env.example`: SQLite cache, gateway ceilings on)

| mode | c | rps | p50 | p99 | errors |
|---|---|---|---|---|---|
| buffered | 1 | 33 | 29.8 ms | 46.0 ms | 0 |
| buffered | 16 | 86 | 173.7 ms | 1,312.7 ms | 43 % (429 + 500) |
| stream | 16 | 99 | 164.9 ms | 1,209.9 ms | 53 % (429 + 500) |

The HTTP 500s are `SQLSTATE[HY000]: database is locked` — the SQLite
cache store serialises the rate-limit counters under concurrency.

### Laravel, tuned (Redis cache, gateway ceilings off)

| mode | c | rps | p50 | p90 | p99 | TTFB p50 |
|---|---|---|---|---|---|---|
| buffered | 1 | 41 | 24.2 ms | 30.6 ms | 36.7 ms | 24.2 ms |
| buffered | 16 | 83 | 135.2 ms | 401.5 ms | 997.5 ms | 135.2 ms |
| stream | 1 | 41 | 24.5 ms | 30.1 ms | 35.7 ms | 24.5 ms |
| stream | 16 | 82 | 131.2 ms | 422.4 ms | 987.9 ms | 131.2 ms |

## Takeaways

- **Overhead ≈ 24 ms p50 per request** at c=1, best case.
- **Throughput ceiling ≈ 80 rps**; latency explodes under concurrency.
- **Streaming TTFB equals total latency** — wrapper streaming is buffered
  and replayed, so clients see no first token until the answer is complete.
- Shipped defaults fail under modest load (database lock).

## Targets for the Go binary

| metric | target |
|---|---|
| overhead p50 (c=1) | ≤ 1 ms |
| overhead p99 (c=16) | ≤ 5 ms |
| throughput (c=16, buffered) | ≥ 10,000 rps on the same host |
| streaming TTFB overhead | ≤ 1 ms (true passthrough) |
| errors under load | 0 |

Raw data and environment details: [`raw/2026-10-16/`](raw/2026-10-16/).
