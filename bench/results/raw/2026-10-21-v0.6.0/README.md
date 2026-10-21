# Raw data — 2026-10-21, v0.6.0 release run

Behind [the v0.6.0 release run](../../2026-10-21-go-v0.6.0-release.md):

- `bench.yaml` — the config of both gateways. `PORT`, `MPORT`, `DATA` and
  `UI` are filled in per version (v0.5.0 gets no `ui:` line); the `bench`
  key is created with `promptgate keys create bench` instead of the
  inline line.
- `run.sh` — the run: five starts each, the proxy A/B, an endpoint, the
  proxy while the UI is busy, the UI pages. It expects `pg05`, `pg06`,
  `loadgen`, `cfg05/`, `cfg06/` and the keys in `k05`, `k06` next to it,
  and the mock on 127.0.0.1:19393.
- `output.txt` — what it printed (request counts and status maps
  removed for width).
