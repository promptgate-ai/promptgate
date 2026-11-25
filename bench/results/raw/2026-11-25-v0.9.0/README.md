# Raw data — 2026-11-25, v0.9.0 release run

Behind [the v0.9.0 release run](../../2026-11-25-go-v0.9.0-release.md):

- `bench.yaml` — the config with the keyword list (cfg09l). cfg081 and
  cfg09 are the same without `lists:`. `codenames.txt` is written by
  the awk line in the release run (the same list the pgfuzz gate uses).
- `run.sh` — three starts each, the proxy A/B of v0.8.1 and v0.9.0 with
  and without the list, MCP tool calls on both. It expects `pg081`,
  `pg09`, `loadgen`, `mockllm`, `mockmcp`, `cfg081/`, `cfg09/`,
  `cfg09l/` and the keys in `k081`, `k09`, `k09l` next to it.
- `output.txt` — what it printed.
