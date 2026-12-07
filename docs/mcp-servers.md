# MCP servers

Part of the [MCP gateway](mcp.md): the settings of the servers behind
it, the protocol versions PromptGate speaks with agents and servers, and
how it runs local programs. An example with every kind of server is on
the [MCP gateway](mcp.md#what-the-mcp-gateway-can-do) page.

## Settings

| key | default | description |
|---|---|---|
| `url` | — | a remote server's MCP endpoint (Streamable HTTP) |
| `headers` | — | sent with every request, e.g. `Authorization`; use `${ENV}` references, values are never logged |
| `oauth` | — | an [OAuth connection](oauth.md#using-a-connection) whose token goes as `Authorization`, renewed by PromptGate (not with an `Authorization` header), or `auto`: [discovered](oauth.md#mcp-servers-oauth-auto) from the server; `security.ssrf.mcp: true` puts remote servers behind the [SSRF check](api-gateway.md#ssrf-protection) |
| `command`, `args` | — | a local program PromptGate starts and talks to over stdin/stdout |
| `env` | — | the program's environment — see [local programs](#local-programs) |
| `dir` | PromptGate's | working directory of the program |
| `start` | `lazy` | `lazy` starts the program on its first call, `eager` with the gateway |
| `idle_stop` | `0` (never) | stop a program unused this long; the next call starts it again |
| `timeout` | `60s` | one call, start of a program included |
| `tools.allow` | all | the tools served, by the server's own names; patterns like `list_*` |
| `tools.deny` | — | tools never served; wins over `allow` |
| `classify` | from annotations | what tools do — `read`, `write`, `delete` — for keys' [access levels](agent-permissions.md), where the server's annotations are missing or wrong |
| `pin` | `log` | watch tool definitions for changes after they were first seen: `log` reports a change, `on` also withholds the changed tool until it is accepted, `off` doesn't watch — [tool pinning](#tool-pinning) |
| `disabled` | `false` | keep the entry, serve nothing from it |

A server has either `url` or `command`. Names are lowercase letters,
digits and `-`.

Settings for all servers:

| key | default | description |
|---|---|---|
| `mcp.separator` | `__` | joins server and tool names |
| `mcp.list_ttl` | `5m` | how long tool, prompt and resource lists are cached; a server's own shorter time wins |
| `mcp.tool_search` | `off` | `on` or `auto` (above 40 tools): agents list a find and a call tool instead of every tool — [tool search](mcp.md#tool-search) |
| `mcp.max_result_bytes` | `4194304` (4 MiB) | largest message accepted from a server or an agent |
| `surfaces.mcp_gateway.mount` | `/mcp` | where agents connect |

A config reload restarts only the servers whose settings changed; an
unchanged local program keeps running.

## Tool pinning

A server can change a tool's description or schema after you approved
it — the classic way to slip instructions into an agent later (a "rug
pull"). PromptGate pins every tool the first time it lists it: a
SHA-256 over the canonical JSON of its `name`, `title`, `description`,
`inputSchema`, `outputSchema` and `annotations`, kept in the request
log. When a server later serves a different definition:

| `pin` | what happens |
|---|---|
| `log` (default) | the tool is served as before; a warning in the log and one [`mcp.tool_changed`](events.md#catalogue) event per change |
| `on` | the same, and the tool is withheld from `tools/list` and its calls are refused (`-32028`, log guard `mcp: tool changed`) until it is accepted — with [tool search](mcp.md#tool-search) too |
| `off` | nothing is pinned or compared |

```yaml
mcp:
  servers:
    github:
      url: https://api.githubcopilot.com/mcp/
      pin: on
```

```bash
promptgate mcp pins                  # every pin; changed tools say CHANGED - waiting
promptgate mcp pins github --json    # the accepted and the changed definition side by side
promptgate mcp accept github/search  # the changed definition becomes the pinned one
promptgate mcp accept github         # every changed tool of the server
promptgate mcp unpin github          # forget the pins; the next listing pins afresh
```

The web UI shows the same on the server's page, with the change as a
diff and an **Accept** button ([web UI](ui-pages.md#mcp-servers)). A
running gateway applies an accept within two seconds; accepts and
unpins are recorded in the [audit trail](audit.md) (`tool.accepted`,
`tool.unpinned`). A server that goes back to the pinned definition is
served again without an accept. Pins need the request log
(`logging.store`); without it nothing is pinned.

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
