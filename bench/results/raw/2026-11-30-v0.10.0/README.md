# Raw data — 2026-11-30, v0.10.0 release run

Behind [the v0.10.0 release run](../../2026-11-30-go-v0.10.0-release.md):

- `bench.yaml` — the config with the `commands` guard (cfg10c); the
  comments name how the other four differ. `codenames.txt` is the
  10,000-entry list of the v0.9.0 run.
- `run.sh` — three starts each, the proxy A/B of v0.9.2 and v0.10 (same
  config), v0.10 with the commands guard, both with request bodies
  stored, MCP tool calls. It expects `pg092`, `pg10`, `loadgen`,
  `mockllm`, `mockmcp`, `cfg092/` … `cfg10b/` with a key each in
  `k092` … `k10b` next to it.
- `output.txt` — what it printed, and the starts measured again with the
  final build.
