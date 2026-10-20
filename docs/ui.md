# Web UI

PromptGate ships a web UI inside the binary: server-rendered pages, a
little plain JavaScript, its fonts and icons — no Node, no CDN, no
request to another host. It is on by default and listens on **its own
port, on localhost only**:

```
  web UI            http://127.0.0.1:7879/
```

The UI is being built up during v0.6; the current build has the page
shell (navigation, light and dark theme, components). Dashboard, logs,
cost, endpoints, keys and config editing follow, then a login.

## Configuration

```yaml
ui:
  enabled: true            # false turns it off
  listen: 127.0.0.1:7879   # its own host:port, apart from API traffic
  mount: /ui               # optional: serve it on the gateway's port under /ui instead
```

| setting | how |
|---|---|
| move it | `ui.listen`, env `PROMPTGATE_UI_LISTEN=127.0.0.1:9000`, flag `start --ui 127.0.0.1:9000` |
| turn it off | `ui.enabled: false`, env `PROMPTGATE_UI_LISTEN=off`, flag `start --ui off` |
| share the gateway's port | `ui.mount: /ui` — then `/ui` redirects to `/ui/`; the path may not overlap `/v1`, `/healthz` or `surfaces.ai_gateway.mount` |

A listen address or `off` from the environment or a flag beats the file;
a listen address replaces a configured `mount`. UI settings are read at
start; a reload logs that a restart is needed.

Until the login arrives, keep the UI on localhost. `start` warns when it
listens on another interface:

```
WARN the web UI is reachable beyond localhost — make sure only trusted people can reach this port
```

In Docker the UI listens on the container's localhost and is therefore
not reachable from outside.

## Security

Every UI response carries a strict Content-Security-Policy: scripts,
styles, fonts and images only from the UI itself, no inline scripts or
styles, no framing (`frame-ancestors 'none'`), forms only to the UI.
Further headers: `X-Content-Type-Options: nosniff`, `X-Frame-Options:
DENY`, `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy` and
`-Resource-Policy: same-origin`. Pages are sent with `Cache-Control:
no-store`.

Assets are served under content-hashed names (`app.3f2a1b9c0d.css`) and
cached by browsers for a year; a new version brings new names.

## Look

The design system is the one of PromptGate v1: Space Grotesk and
JetBrains Mono (embedded, SIL Open Font License — see `promptgate
licenses`), ink and paper tones with a lime accent. The theme follows
the system setting until it is switched in the top bar; the choice is
kept in the browser.
