# Raw data — 2026-12-02, v0.11.1 release run

Behind [the v0.11.1 release run](../../2026-12-02-go-v0.11.1-release.md):

- `run.sh` — the v0.11.0 run with `pg110` (v0.11.0) and `pg111`
  (v0.11.1), the configs, keys and `tool.json` of
  [raw/2026-12-02-v0.11.0](../2026-12-02-v0.11.0/) in `cfg110/`,
  `cfg111/`, `k110`, `k111`.
- `output.txt` — what it printed. Round 1 ran while other work loaded
  the machine (v0.11.0's tool row at 1,081 req/s); compare round 2.
- `inspect_bench_test.go.txt` — the in-process benchmark of the same
  request through the guardrails (`guard.Set.Inspect`), dropped into
  `internal/guard/builtin` of either release.
