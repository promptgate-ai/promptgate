# OAuth connections

Many APIs and remote MCP servers want OAuth tokens instead of a static
key. PromptGate holds them: you connect once, PromptGate keeps the
tokens encrypted, refreshes them, and sends them upstream for the
[API Gateway](api-gateway.md) and the [MCP gateway](mcp.md). The agents
and apps calling through PromptGate only ever hold their `pg_` key.

```yaml
oauth:
  redirect_url: https://gw.example.com/ui/oauth/callback   # default: /oauth/callback on the web UI
  connections:
    github:
      preset: github
      client_id: ${GITHUB_CLIENT_ID}
      client_secret: ${GITHUB_CLIENT_SECRET}
      scopes: [repo, "read:user"]          # default: the preset's
    zendesk:
      preset: zendesk
      client_id: ${ZENDESK_CLIENT_ID}
      client_secret: ${ZENDESK_CLIENT_SECRET}
      config: { subdomain: acme }           # the preset's per-tenant fields
    billing:                                # no preset: everything explicit
      grant: client_credentials
      token_url: https://auth.example.com/oauth/token
      client_id: svc-promptgate
      client_secret: ${BILLING_SECRET}
      token_auth: basic
      params: { audience: https://billing.example.com }
```

| Field | Default | Meaning |
|---|---|---|
| `preset` | — | a [built-in provider](#presets); fills in the URLs and quirks |
| `grant` | `authorization_code` | `authorization_code`: a person consents once; `client_credentials`: machine to machine |
| `client_id` / `client_secret` | — | the OAuth app registered with the provider; the secret is required for `client_credentials` |
| `scopes` | the preset's | scopes requested, joined the way the provider expects |
| `config` | — | the preset's per-tenant fields, checked against their patterns |
| `authorize_url`, `token_url`, `refresh_url`, `revoke_url` | the preset's | override the preset, or set them without one; `https` only (`http` for `localhost`) |
| `token_auth` | the preset's, else `post` | client authentication at the token endpoint: `post` (form body) or `basic` |
| `pkce` | the preset's, else `true` | send an S256 code challenge |
| `params` | — | extra parameters of the authorization request (and of a `client_credentials` token request), e.g. `audience`; PromptGate's own (`state`, `redirect_uri`, …) can't be set |
| `disabled` | `false` | keep the entry, use no token |

Names are lowercase letters, digits and `-` (max 32). Client secrets
belong in the environment (`${…}`), like every other secret in the
config.

## Presets

`promptgate oauth presets` lists the 30 built-in providers,
`promptgate oauth presets <name>` shows one — URLs, default scopes,
PKCE, client authentication, the API's base URL and the tenant fields
it needs.

| | |
|---|---|
| Any account | `airtable`, `asana`, `bitbucket`, `calendly`, `discord`, `dropbox`, `figma`, `github`, `gitlab`, `google`, `hubspot`, `linear`, `linkedin`, `microsoft`, `notion`, `slack`, `stripe`, `zoom` |
| Per tenant (`config`) | `auth0` (`domain`), `freshdesk` (`subdomain`), `gitlab-self-hosted` (`domain`), `mailchimp` (`dc`), `microsoft-tenant` (`tenant_id`), `okta` (`domain`), `pipedrive` (`company_domain`), `salesforce` (`instance`), `servicenow` (`instance`), `shopify` (`shop`), `snowflake` (`account`), `zendesk` (`subdomain`) |

What the presets get right that PromptGate v1 got wrong:

- **PKCE** (S256) is on for every provider unless it rejects it
  (`stripe`, `mailchimp`); v1 stored the flag and never sent a
  challenge, so Airtable and GitLab failed.
- **Client authentication** follows the provider: `basic` for Notion,
  Zoom, Bitbucket, Airtable, Figma, Pipedrive and Snowflake.
- **Refresh tokens** at all: Google gets `access_type=offline` and
  `prompt=consent`, Dropbox `token_access_type=offline`; Figma refreshes
  at its own endpoint.
- **Tenant fields** are checked on load against their patterns, and
  every field is used — Mailchimp's data center and Pipedrive's company
  domain name the API host.

## Where tokens live

Tokens are stored in the request log's database (`logging.store`),
encrypted with AES-256-GCM. The key is `PROMPTGATE_SECRET_KEY` (32
bytes, base64 — `openssl rand -base64 32`) or, without it, `secret.key`
next to the config file, which PromptGate creates (mode 0600) on first
use. The database alone reveals nothing; keep the key out of database
backups. A lost or changed key doesn't break anything: the connections
show as disconnected and are connected again.

A pending authorization is stored only as the SHA-256 of its `state`,
expires after ten minutes and works once.
