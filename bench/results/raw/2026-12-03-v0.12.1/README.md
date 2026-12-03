# Raw data — 2026-12-03, v0.12.1 release run

Behind [the v0.12.1 release run](../../2026-12-03-go-v0.12.1-release.md):

- `run.sh` — three starts each, v0.12.0 against v0.12.1 with the plain
  and the tool request of [raw/2026-12-02-v0.11.0](../2026-12-02-v0.11.0/),
  then MCP tool calls and the merged `tools/list` of ten servers. The
  configs are the v0.12.0 run's cfg12 (cfg121 on port 27844, metrics
  29844), with `mcp.tool_search` unset — off, the default. It expects
  `pg12`, `pg121`, `loadgen`, `mockllm`, `mockmcp`, `cfg12/`, `cfg121/`,
  `tool.json` and a key each in `k12`, `k121`.
- `output.txt` — what it printed.
