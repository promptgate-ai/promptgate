# Raw data — 2026-12-03, v0.12.0 release run

Behind [the v0.12.0 release run](../../2026-12-03-go-v0.12.0-release.md):

- `bench.yaml` — the config of the third gateway (cfg12a): the v0.11.0
  release config with `classify: { tool3: read }` on MCP server s0; its
  `bench` key has `access: { "*": read }`. cfg111 (v0.11.1) and cfg12
  (v0.12.0) are the same without `classify`, with a full key.
  `codenames.txt` is the gate's 10,000-entry list; `tool.json` is the
  one of [raw/2026-12-02-v0.11.0](../2026-12-02-v0.11.0/).
- `run.sh` — three starts each, v0.11.1 against v0.12.0 with the plain
  and the tool request, MCP tool calls on all three. It expects `pg111`,
  `pg12`, `loadgen`, `mockllm`, `mockmcp`, `cfg111/`, `cfg12/`,
  `cfg12a/`, `tool.json` and a key each in `k111`, `k12`, `k12a`.
- `output.txt` — what it printed.
