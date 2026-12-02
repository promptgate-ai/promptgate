# Raw data — 2026-12-02, v0.11.0 release run

Behind [the v0.11.0 release run](../../2026-12-02-go-v0.11.0-release.md):

- `bench.yaml` — the config of both gateways (cfg11; cfg10 differs in
  its ports). `codenames.txt` is the 10,000-entry list of the v0.9.0 run.
- `tool.json` — the second request: an agent turn whose tool result is
  a 3.3 KB mail (prose from `docs/budgets.md`).
- `run.sh` — three starts each, then v0.10.0 against v0.11.0 with the
  plain and the tool request, MCP tool calls. It expects `pg10`, `pg11`,
  `loadgen`, `mockllm`, `mockmcp`, `cfg10/`, `cfg11/`, `tool.json` and
  a key each in `k10`, `k11` next to it.
- `output.txt` — what it printed.
