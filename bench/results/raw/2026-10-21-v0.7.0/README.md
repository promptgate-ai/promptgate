# Raw data — 2026-10-21, v0.7.0 release run

Behind [the v0.7.0 release run](../../2026-10-21-go-v0.7.0-release.md):

- `bench.yaml` — the config of both gateways. `PORT`, `MPORT` and `DATA`
  are filled in per version; v0.7.0 gets the `mcp:` section with ten
  servers; the `bench` key is created with `promptgate keys create bench`.
- `run.sh` — the run: three starts each, the proxy A/B against v0.6.0,
  then MCP tool calls direct to the mock and through the gateway, and
  the merged `tools/list` of ten servers. It expects `pg06`, `pg07`,
  `loadgen`, `mockllm`, `mockmcp`, `cfg06/`, `cfg07/` and the keys in
  `k06`, `k07` next to it.
- `output.txt` — what it printed.
