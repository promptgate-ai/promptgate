# Security policy

PromptGate sits between agents and the keys, tools and data they reach,
so we take reports seriously and answer them first.

## Reporting a vulnerability

Write to **security@promptgate.dev** — not to a public issue, discussion
or pull request. Please include:

- the version (`promptgate version`) and the platform,
- what an attacker can do, and what they need for it (a `pg_` key, a
  web UI account, network access to which port, a crafted model answer,
  tool result or document …),
- the steps or a config and request that show it.

We confirm a report within 3 working days, tell you within 10 what we
found and what we plan, and keep you posted until a fix is out. We
credit reporters in the changelog unless you'd rather not be named.
Please give us 90 days, or until a fix is released, before you publish.

## What counts

Anything that breaks a promise the docs make, for example:

- a request, tool call or API call that reaches a provider, MCP server
  or API the key may not use, or above its access level, or without an
  approval it needs;
- a guardrail bypass — content a guard should block or mask reaching a
  model or an agent — that pgfuzz doesn't already list as a known limit
  ([quality gate](docs/quality-gate.md));
- secrets leaking: provider keys, OAuth tokens, `pg_` keys, request
  content stored encrypted, the secret key;
- the web UI or Management API doing what the signed-in user or key may
  not; cross-site request forgery; SSRF past the API Gateway's check;
- a tampered release, self-update or install script being accepted.

Not a vulnerability on its own: a guardrail missing a paraphrase it
documents as a limit, denial of service through limits you configured
yourself, or findings that need an attacker who can already edit the
config file or run commands as the PromptGate user.

## Supported versions

Fixes go into the latest release; there are no long-term branches before
1.0. Update with `promptgate update` (signed) or your package manager.
