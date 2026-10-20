# Web UI

PromptGate ships a web UI inside the binary: server-rendered pages, a
little plain JavaScript, its fonts and icons — no Node, no CDN, no
request to another host. It is on by default and listens on **its own
port, on localhost only**.

The UI is being built up during v0.6; the current build has the sign-in,
the dashboard, the request log, cost, AI Gateway endpoints with evals,
the playground, keys and the config file editor. Policies follow.

## First start

The first start creates the user `admin` with a random password and
shows it once:

```
  web UI            http://127.0.0.1:7879/
  web UI sign-in    admin / 7hKq…
                    first start: shown once (also in ~/.local/share/promptgate/ui-initial-password) — you choose your own password after signing in
```

The password is also saved next to the database (`ui-initial-password`,
readable only by the gateway's user), for services whose output nobody
watches. After signing in, `admin` must choose a password of their own;
the file is deleted then.

## Dashboard

The home page shows the gateway at a glance and refreshes itself every
30 seconds while the tab is visible:

- **today** (from midnight in `budgets.timezone`): requests with the
  change against yesterday by the same hour, error rate, p95 and p50
  latency, spend, and this month's spend
- **requests per hour** over the last 24 hours, failed ones in red, and
  **spend per day** over the last 30 days — hover a bar for its numbers
- the five **busiest models and keys** today
- the six **budgets** closest to their limit (amber from 80 %, red when
  used up) — the same numbers as `promptgate budgets`
- endpoint **anomalies** of the last hour, and the **gateway**: address,
  default provider, auth mode, keys, aliases, endpoints, uptime

Everything comes from the request log's per-minute stats, so the page
costs the same however many requests were logged. The 30-day chart is
kept for five minutes. Charts are drawn on the server as SVG — no
JavaScript library.

## Logs

**Logs** lists every request, newest first, 100 per page — the same log
as `promptgate logs`. Filter by time (last hour, 24 hours, 7 days,
everything), status (`429`, `5xx`), model, provider, key, end user,
endpoint and session; the fields suggest the configured names. An end
user is matched the way it is logged, so with `users.log: hashed` you
can type the plain id. Each row shows tokens, cost, duration and what
happened on the way: streamed, answered from the endpoint cache, a
fallback, a guardrail finding, an endpoint route, an error.

**Live** adds new requests on top as the gateway logs them, for the
current filter. The page asks the log for rows newer than the last one
once a second (server-sent events), so the live view never touches the
request path; at most 32 live views are open at once, and they end on
sign-out.

A request's page shows everything logged about it, with links to the
requests of the same key, end user, endpoint, session or model. With
`logging.bodies: true` it also shows what the provider got (after
guardrails) and what it answered, up to 1 MB each.

## Cost

**Cost** shows spend over the last 7, 30 or 90 days, this month or last
month (days in `budgets.timezone`): total spend and requests against
the period before, cost per request, tokens, a bar per day, and a table
by model, provider, key, endpoint or end user with each one's share.
Requests without a price count as $0 and are pointed out, so a missing
`pricing:` entry doesn't hide spend. Below are all budgets with what
they have used today and this month.

**Export CSV** downloads the range as one row per day and group — day,
name (and key, for end users), requests, errors, input, output and
cached tokens, unpriced requests and cost in USD. Names that start like
a spreadsheet formula (`=`, `+`, `-`, `@`) get a leading `'`, since
model names and user ids come from clients.

The page reads the per-day totals; they are kept as long as
`logging.stats_retention` (90 days by default).

## Endpoints

**Endpoints** lists the [AI Gateway endpoints](endpoints.md) with their
model, version, input mode, features and today's requests, failures,
p95 and spend.

An endpoint's page shows today's numbers, its variables with their
rules, how to call it (curl to `/gw/<name>`, and as `model:
"endpoint:<name>"` from any OpenAI SDK), and:

- **Prompt preview** — fill in sample values and see the system prompt
  and user message exactly as the endpoint builds them, or the problems
  it would answer with. Nothing is sent to a provider.
- **Versions** — every version the gateway loaded, with the requests it
  served; compare one with the running version, or restore it (its
  definition is written back).
- **Definition** — the endpoint as written in its file, comments
  included.
- **Disable / enable / delete** from the ⋮ menu.

**New endpoint** and **Edit** open a form: name, model, description,
system prompt, template, streaming, disabled, a table of variables
(type, required, default, allowed values, length and range, pattern,
description), and the other settings — params, client_params, schemas,
output_retries, routes, sessions, cache — as YAML. **Check and show
changes** validates and lists the changed lines; saving goes through the
same path as the config editor (checked like `promptgate validate`,
conflicts refused, backup, atomic write, one reload).

New endpoints are written to the endpoints directory as `<name>.yaml`;
endpoints under `endpoints:` in the config file are changed in place.
Only what changed is rewritten: values that stay the same keep their
layout and comments.

## Playground

**Playground** sends a request through the running gateway and shows the
answer as it streams in, with status, latency, time to first byte,
tokens, cost, the model that answered, the endpoint route, answer
cache, fallback and guardrail findings.

- **Endpoint** — pick an endpoint and fill in its variables (or a
  message, for endpoints without variables).
- **Model** — any alias or `provider:model`, with a system prompt,
  temperature and max tokens.
- **Request** — a raw request body for any API route. **Replay** on a
  logged request (with `logging.bodies`) opens it here as the provider
  got it, aimed at the model that answered — change the model to
  compare.

Requests run inside the gateway's process as the key `ui:<user>`: the
same guardrails, rate limits and budgets apply, they are logged and
charged like any client's, and they appear in the logs under that key.
Only the UI's own code can make such requests — the identity is carried
in-process and can't be sent over the network. With `auth.mode:
passthrough` the gateway has no provider keys of its own, so the
playground asks for yours and sends it instead. An optional end user is
sent in `users.header`.

## Evals

An endpoint's **Evals** tab runs its test cases — `evals/<endpoint>.yaml`
next to the config, the file `promptgate eval` runs in CI — through the
running gateway and shows each case's answer, latency, tokens and what
it missed (status, contains, not_contains, matches, max_latency,
max_output_tokens). Without a file it shows an example to start from.
Runs are real provider calls, made and logged as `ui:<user>`.

## Keys

**Keys** lists the `pg_` keys with what they may use, their end-user
policy, when they were last used and today's requests and spend.

- **New key** — a name, the providers and AI Gateway endpoints it may
  use (none checked: all) and its end-user policy (`optional`,
  `required`, `ignore`). The key is shown **once**, with how to use it;
  only its SHA-256 hash is stored, so it can't be shown again.
- On a key's page: change providers, endpoints and policy, **rotate**
  its secret (the old one stops working at once; the new one is shown
  once), **disable**, **enable** or **delete** it, and jump to its logs
  and cost.
- The UI writes `keys.yaml` (`auth.keys_file`) — the file `promptgate
  keys` manages — through the checked write path, and the gateway
  applies the change to the next request. Keys listed under `keys:` in
  the config file are shown read-only; change them there.

## Config file

**Config file** edits `promptgate.yaml` as text, with line numbers and
colours for keys, values, comments and `${NAME}` references. What you
type is what is written — comments, blank lines and layout stay yours.

- **Check and show changes** validates the text and lists the changed
  lines against the file on disk.
- **Save and reload** (⌘/Ctrl-S) checks the file exactly like
  `promptgate validate` — with the keys file, endpoints directory,
  environment and flags — and refuses it with the reason when the
  gateway couldn't run it. A valid file is written atomically (a reader
  never sees half of it), with its permissions kept, and the gateway
  reloads it at once; the page says if that reload fails.
- **Conflicts:** the editor remembers which version of the file it
  opened. If the file changed since — edited by hand, by `promptgate
  keys`, or in another tab — saving is refused instead of overwriting
  that change, and the changes are shown against the current file.
- **Backups:** every save keeps the previous version in
  `.promptgate-backups/` next to the file (the last 20); the page lists
  them.
- `${NAME}` references are never expanded into the file: secrets stay
  in the environment.

Each save is recorded in the audit trail with the number of changed
lines.

## Users

Users live in the request log's database (`logging.store`), not in the
config: they are state, like the log. With `logging.store: off` there is
nowhere to keep them, and the UI stays off (`start` says so).

```bash
promptgate ui users                      # list
promptgate ui users add alice            # asks for the password twice
promptgate ui users remove alice         # also ends her sessions
promptgate ui passwd admin               # forgot it? set a new one
echo "$PW" | promptgate ui passwd admin --password-stdin
```

Without a terminal and without `--password-stdin`, `add` and `passwd`
print a random password that must be changed at the next sign-in. These
commands work with or without a running gateway. Every user can do
everything; there are no roles.

Passwords need at least 12 characters. They are stored as PBKDF2-SHA256
hashes (600,000 iterations, a salt per user) — from Go's standard
library, no third-party crypto.

## Sessions and protection

| | |
|---|---|
| session | a random 256-bit token in a cookie (`HttpOnly`, `SameSite=Strict`, `Secure` with `ui.secure_cookies`); only its SHA-256 is stored, so the database alone can't sign anyone in |
| lifetime | ends after `ui.session_ttl` (12h) without activity, and after seven days at most; sessions survive gateway restarts |
| sign-out | ends the session; changing a password ends all of that user's sessions except the current one |
| failed sign-ins | 5 per user name and 20 per address within 15 minutes, then `429` until the window ends; unknown names take as long as wrong passwords |
| cross-site requests | refused for every form post (`Sec-Fetch-Site` / `Origin`); each form and script also sends the session's CSRF token |
| audit | sign-ins, failed sign-ins, sign-outs, password changes and user changes, with the address (behind `server.trusted_proxies`, the client's) |

Every response carries a strict Content-Security-Policy: scripts,
styles, fonts and images only from the UI itself, no inline scripts or
styles, no framing, forms only to the UI. Further headers:
`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
`Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy` and
`-Resource-Policy: same-origin`. Pages are sent with `Cache-Control:
no-store`; assets have content-hashed names and are cached for a year.

## Configuration

```yaml
ui:
  enabled: true            # false turns it off
  listen: 127.0.0.1:7879   # its own host:port, apart from API traffic
  mount: /ui               # optional: serve it on the gateway's port under /ui instead
  session_ttl: 12h         # 5m to 7d
  secure_cookies: false    # true when the UI is reached over HTTPS
```

| setting | how |
|---|---|
| move it | `ui.listen`, env `PROMPTGATE_UI_LISTEN=127.0.0.1:9000`, flag `start --ui 127.0.0.1:9000` |
| turn it off | `ui.enabled: false`, env `PROMPTGATE_UI_LISTEN=off`, flag `start --ui off` |
| share the gateway's port | `ui.mount: /ui` — then `/ui` redirects to `/ui/`; the path may not overlap `/v1`, `/healthz` or `surfaces.ai_gateway.mount` |

A listen address or `off` from the environment or a flag beats the file;
a listen address replaces a configured `mount`. UI settings are read at
start; a reload logs that a restart is needed.

Reaching the UI from other machines: put it behind a reverse proxy with
HTTPS and set `ui.secure_cookies: true` (and `server.trusted_proxies`,
so throttling and the audit see real addresses). `start` warns when the
UI listens beyond localhost without secure cookies:

```
WARN the web UI is reachable beyond localhost over plain HTTP — put it behind HTTPS and set ui.secure_cookies
```

The Docker image listens on `0.0.0.0:7879` inside the container — see
[install](install.md#docker) for publishing it.

## Look

The design system is the one of PromptGate v1: Space Grotesk and
JetBrains Mono (embedded, SIL Open Font License — see `promptgate
licenses`), ink and paper tones with a lime accent. The theme follows
the system setting until it is switched in the top bar; the choice is
kept in the browser.
