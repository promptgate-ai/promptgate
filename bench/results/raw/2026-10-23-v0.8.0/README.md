# Raw data — 2026-10-23, v0.8.0 release run

Behind [the v0.8.0 release run](../../2026-10-23-go-v0.8.0-release.md):

- `bench.yaml` — the config of both gateways. `PORT`, `MPORT` and `DATA`
  (an absolute directory: a relative `logging.store` lives in the OS
  data directory) are filled in per version, `HASH` with the `bench`
  key's hash; `APIS` becomes nothing for v0.7.0 and, for v0.8.0, one API
  `llm` on the mock provider (`private: true`, a static Authorization).
- `run.sh` — the run: three starts each, the proxy A/B against v0.7.0,
  MCP tool calls on both, then the API Gateway on v0.8.0 against the
  mock directly. It expects `pg07`, `pg08`, `loadgen`, `mockllm`,
  `mockmcp`, `cfg07/`, `cfg08/` and the keys in `k07`, `k08` next to it.
- `output.txt` — what it printed, and a second, alternating proxy A/B at
  one client.
