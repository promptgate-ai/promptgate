# MCP gateway

Agents reach far more than models: through the
[Model Context Protocol](https://modelcontextprotocol.io) they read
repositories, tickets, files and databases, and every tool result goes
straight back into the prompt. PromptGate puts those servers behind one
MCP endpoint, so an agent needs one entry in its config and every tool
call is logged, rate-limited and inspected like model traffic.

```
agent ──▶ PromptGate /mcp ──┬──▶ github   (remote, Streamable HTTP)
                            ├──▶ linear   (remote, Streamable HTTP)
                            └──▶ files    (local program over stdio)
```

Tools are renamed `<server>__<tool>` — `github__create_issue`,
`files__read_file` — so names from different servers never clash.

## Servers

```yaml
mcp:
  servers:
    github:                              # remote server
      url: https://api.githubcopilot.com/mcp/
      headers: { Authorization: "Bearer ${GITHUB_TOKEN}" }
      timeout: 30s
    files:                               # local program
      command: npx
      args: [-y, "@modelcontextprotocol/server-filesystem", /srv/docs]
      env: { NODE_OPTIONS: --max-old-space-size=256 }
      idle_stop: 10m
    linear:
      url: https://mcp.linear.app/mcp
      tools:
        allow: [list_issues, get_issue]  # only these
```

| key | default | description |
|---|---|---|
| `url` | — | a remote server's MCP endpoint (Streamable HTTP) |
| `headers` | — | sent with every request, e.g. `Authorization`; use `${ENV}` references, values are never logged |
| `command`, `args` | — | a local program PromptGate starts and talks to over stdin/stdout |
| `env` | — | the program's environment — see [Local programs](#local-programs) |
| `dir` | PromptGate's | working directory of the program |
| `start` | `lazy` | `lazy` starts the program on its first call, `eager` with the gateway |
| `idle_stop` | `0` (never) | stop a program unused this long; the next call starts it again |
| `timeout` | `60s` | one call, start of a program included |
| `tools.allow` | all | the tools served, by the server's own names; patterns like `list_*` |
| `tools.deny` | — | tools never served; wins over `allow` |
| `disabled` | `false` | keep the entry, serve nothing from it |

A server has either `url` or `command`. Names are lowercase letters,
digits and `-`.

Settings for all servers:

| key | default | description |
|---|---|---|
| `mcp.separator` | `__` | joins server and tool names |
| `mcp.list_ttl` | `5m` | how long tool, prompt and resource lists are cached; a server's own shorter time wins |
| `mcp.max_result_bytes` | `4194304` (4 MiB) | largest message accepted from a server |
| `surfaces.mcp_gateway.mount` | `/mcp` | where agents connect |

A config reload restarts only the servers whose settings changed; an
unchanged local program keeps running.

## Keys, limits and guardrails

```yaml
keys:
  - name: claude-code
    mcp: [github, files, linear/get_issue]   # servers or single tools; empty = all
limits:
  mcp:
    files: 120/m                             # per server …
    github/create_issue: 10/h                # … or per tool
    "*": 600/m                               # every server without its own entry
guardrails:
  secrets: { action: block }                 # global rules cover tool calls too
  mcp:
    files: { pii: { action: redact } }       # per server, the key's rules still win
```

## Protocol versions

MCP changed shape with version 2026-07-28: requests carry their protocol
version and capabilities themselves, sessions and the `initialize`
handshake are gone. Most agents and servers still speak the earlier
versions. PromptGate speaks both, on both sides:

- **Agents:** a request with per-request metadata is served statelessly;
  an `initialize` opens a session (`Mcp-Session-Id`) in the version the
  agent asked for. Versions 2026-07-28, 2025-11-25, 2025-06-18 and
  2025-03-26.
- **Servers:** PromptGate asks each server once with `server/discover`.
  A modern server answers it; a legacy one gets `initialize` and a
  session. The answer is remembered — for a local program across its
  restarts. A forgotten session (the server restarted) is opened again.

Agent and server need not match: a legacy agent can use a modern server
and the other way round. PromptGate introduces itself to servers with
its own identity and capabilities; an agent's never reach them.

Not forwarded: sampling, roots and elicitation (a server asking the agent
for input mid-call — answered with "not supported"), and the deprecated
HTTP+SSE transport of 2024-11-05.

## Local programs

PromptGate starts a local server on its first call (or with the gateway,
`start: eager`) and stops it on shutdown, on reload when its settings
changed, and after `idle_stop`.

- **Environment:** a program inherits only `PATH`, `HOME`, `USER`,
  `LANG`, `TMPDIR`, `TZ` and the basic Windows variables
  (`SystemRoot`, `APPDATA`, `TEMP`, …). Provider keys and other secrets in
  PromptGate's environment stay out; give a program what it needs under
  `env`, ideally as `${ENV}` references.
- **Process tree:** each program runs in its own process group (Linux,
  macOS) or job object (Windows), so stopping it also ends what it
  started — `npx` and the `node` behind it. Stopping closes stdin first,
  then sends SIGTERM, then SIGKILL, two seconds apart. On Linux and
  Windows the programs end with PromptGate even if it crashes.
- **Crashes:** a program that exits is started again on the next call,
  after a pause that doubles from one second to a minute while it keeps
  crashing, and resets after it ran for 30 seconds.
- **Output:** what a program writes to stderr goes to PromptGate's log
  (shortened, at most 50 lines per 10 seconds); stray lines on stdout
  that aren't MCP messages are logged and skipped.

## Command line

`promptgate mcp` connects to the servers directly — local programs are
started and stopped again — so it works without a running gateway.

| command | description |
|---|---|
| `mcp servers` | every server with transport, target, status, protocol version and tool count; exit 1 if one fails; `--timeout`, `--json` |
| `mcp tools [server]` | the tools agents see, `<server>__<tool>` and the first line of the description, after `tools.allow`/`deny`; `--json` prints the full definitions |

```
$ promptgate mcp servers
NAME    TRANSPORT  TARGET                                    STATUS  PROTOCOL                TOOLS
files   stdio      npx -y @modelcontextprotocol/server-file… ok      2025-06-18 (legacy)     14
github  http       https://api.githubcopilot.com/mcp/        ok      2026-07-28 (modern)     51
```
