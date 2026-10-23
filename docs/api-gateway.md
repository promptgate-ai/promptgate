# API Gateway

Agents and apps call more than models and MCP servers: plain HTTP APIs —
GitHub, Jira, an internal service. The API Gateway puts those calls
behind the same `pg_` keys: one route per API, the real credential lives
only in PromptGate, and every call is logged and rate-limited like model
traffic.

```
client ──▶ PromptGate /api/github/repos/acme/app ──▶ https://api.github.com/repos/acme/app
           (pg_ key)                                  (Authorization from PromptGate)
```

## Configuration

```yaml
surfaces:
  api_gateway: { mount: /api }           # default
apis:
  github:
    url: https://api.github.com          # base; the path below /api/github is joined to it
    methods: [GET, POST, PATCH]          # default: GET HEAD POST PUT PATCH DELETE OPTIONS
    headers:
      forward: [accept, content-type, x-github-api-version]   # allowlist; default: all but blocked
      block: [x-debug]
      set:
        Authorization: "Bearer ${GITHUB_TOKEN}"
        X-Caller: "{{ key }}"
    timeout: 30s                         # whole call; default 30s
    max_request_bytes: 10485760          # default 10 MiB
    max_response_bytes: 104857600        # default 100 MiB
    query: keep                          # keep | drop the caller's query string
    retries: 0                           # 0–5; idempotent methods only
  inventory:
    url: http://10.0.4.12:8080/v1
    private: true                        # an internal service: skip the SSRF check
keys:
  - name: ci
    apis: [github]                       # empty: every API
```

| Field | Default | Meaning |
|---|---|---|
| `url` | — | absolute `http(s)` base URL, without query, fragment or credentials |
| `methods` | all seven | allowed methods; others answer 405 |
| `headers.forward` | all | caller headers passed on; `Authorization`, `Cookie`, `Host`, `Proxy-*` and hop-by-hop headers never are |
| `headers.block` | — | caller headers dropped |
| `headers.set` | — | headers added or overridden; `${ENV}` and the placeholders `{{ key }}`, `{{ user }}`, `{{ request_id }}`; never logged or shown |
| `timeout` | `30s` | one call up to the end of the response |
| `max_request_bytes` / `max_response_bytes` | 10 MiB / 100 MiB | body caps in both directions |
| `query` | `keep` | `drop` sends no query string upstream |
| `retries` | `0` | repeats `GET`, `HEAD`, `OPTIONS`, `PUT`, `DELETE` after a connection error, 502, 503 or 504 |
| `private` | `false` | allow a private, loopback or link-local destination |
| `forwarded` | `false` | add `X-Forwarded-For` and `X-Forwarded-Proto` |
| `disabled` | `false` | keep the entry, answer 404 |

Names are lowercase letters, digits and `-` (max 32). Header values are
checked on load: control characters (CR, LF) and unknown placeholders
are refused, and so are headers the gateway sets itself (`Host`,
`Content-Length`, `Transfer-Encoding`, `Connection`, …).

## SSRF protection

An API Gateway that forwards to configured URLs must not become a door
into the network it runs in. Every outbound connection of the API
Gateway — and of OAuth token requests — is checked **when it is
dialled**, on the address actually connected to: after DNS, for every
connection, so a name that resolves to a public address first and to
`127.0.0.1` a moment later (DNS rebinding) is still refused.

Refused destinations:

- loopback (`127.0.0.0/8`, `::1`), unspecified (`0.0.0.0/8`, `::`)
- private (`10/8`, `172.16/12`, `192.168/16`, `fc00::/7`)
- link-local, including the cloud metadata services (`169.254/16`,
  `169.254.169.254`, `fe80::/10`, `fd00:ec2::254`)
- shared CGNAT space (`100.64/10`), multicast, broadcast, reserved,
  documentation and benchmarking ranges
- IPv4 written as IPv6 — mapped (`::ffff:127.0.0.1`), NAT64
  (`64:ff9b::7f00:1`), 6to4 (`2002:7f00:1::`) — is judged by its IPv4
  address

Exceptions:

```yaml
security:
  ssrf:
    allow: [10.0.5.0/24, 192.168.1.10, intranet.example.com]  # IPs, CIDRs, exact host names
    mcp: false            # true: check remote MCP servers too (off: they often run on localhost)
```

An API with `private: true` skips the check entirely. It can be set in
the YAML and in the web UI, but never through PromptGate's own MCP
write tools: an agent can't open a path into the internal network.

When an HTTP proxy from the environment (`HTTPS_PROXY`) is used, the
connection goes to the proxy, so the target's addresses are checked
before the request instead; the proxy resolves the name again, which
leaves a small rebinding window. Use `NO_PROXY` or no proxy where that
matters.

Redirects are never followed: a 3xx answer goes back to the caller as
it is.
