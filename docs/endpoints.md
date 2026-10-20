# AI Gateway endpoints

An endpoint is a named prompt. You own the system prompt, the template,
the model and its parameters in the config; apps only send the values
that change, as typed variables. Apps call `summarize-ticket` instead of
hard-coding prompts and model ids, and you change the prompt or the model
without touching an app.

> **Status:** endpoints are defined, validated and versioned in v0.5
> development builds. Serving them on `/gw/{name}` and as
> `model: "endpoint:{name}"` follows in the next step of v0.5.

## Defining endpoints

Endpoints live under `endpoints:` in the config, or one per file in the
endpoints directory — `endpoints/<name>.yaml` next to the config by
default, `endpoints_dir` to move it. A file holds one endpoint; its name
is the file name. A name defined in both places is an error. A running
gateway reloads both within seconds.

```yaml
# endpoints/summarize-ticket.yaml
description: Summarise a support ticket for the agent on duty
model: claude                  # an alias, provider:model, or a model of the default provider
params: { temperature: 0.2, max_tokens: 400 }
client_params: [max_tokens]    # params a client may set itself; default none
system: |
  You summarise support tickets for {{ product }}.
template: |
  Ticket ({{ priority }}):
  {{ body }}
variables:
  product:  { default: PromptGate }
  priority: { type: enum, values: [low, normal, high] }
  body:     { type: text, max_length: 20000 }
```

| key | default | description |
|---|---|---|
| `description` | — | shown by `promptgate endpoints` |
| `model` | required | what answers: a [model alias](routing.md#model-aliases), `provider:model`, or a model of the default provider |
| `params` | — | request fields such as `temperature`, `max_tokens`; `model`, `messages`, `stream`, `input` and `system` are set by the endpoint itself |
| `client_params` | — | which `params` a client may override; all others are the endpoint's |
| `system` | — | system prompt; may use variables |
| `template` | — | the user message; see below |
| `variables` | — | typed inputs, see below |
| `stream` | `true` | whether clients may stream the answer |
| `disabled` | `false` | answer 404 without deleting the endpoint |

Names are lowercase letters, digits, `-` and `_` (at most 64): they become
part of URLs. Files are read like the config, strictly and with
`${ENV}` references expanded (`$$` for a literal `$`).

## Templates

`{{ name }}` inserts a variable; spaces inside the braces are optional.
Templates are compiled when the config loads, so a request only joins
text: a value is inserted as it is and never read as a template, even if
it contains `{{ … }}`.

- A placeholder naming no declared variable is an error at load.
- A declared variable that neither `system` nor `template` uses is an
  error too — usually a typo.
- `\{{` writes a literal `{{`. Any other `{{` that isn't a placeholder
  (`{{#each}}`, JSON such as `{{"a":1}}`) stays as it is.

**Without variables** clients send ordinary `messages`. The endpoint adds
its system prompt, and a `template` must contain `{{ input }}`, which
wraps each user message — `"Answer in German: {{ input }}"`. Without a
template the messages pass unchanged.

## Variables

Clients send `{"variables": {"priority": "high", "body": "…"}}`.

| type | accepts | inserted as |
|---|---|---|
| `string` (default) | a string on one line | as sent |
| `text` | a string, line breaks allowed | as sent |
| `int` | a whole number, also as a string (`"3"`) | `3` |
| `float` | a number, also as a string | shortest form (`0.25`) |
| `bool` | `true`/`false`, also `"yes"`, `"no"`, `"on"`, `"off"`, `1`, `0` | `true` / `false` |
| `date` | `2026-10-20` or an RFC 3339 time | as sent |
| `enum` | one of `values` | as sent |

| option | description |
|---|---|
| `required` | default `true`, or `false` when a `default` is set; an empty string counts as missing |
| `default` | used when the variable is absent or `null` |
| `max_length` | longest `string` / `text`, in characters |
| `min`, `max` | bounds for `int` and `float` |
| `pattern` | regular expression (RE2 syntax) a string must match, e.g. `^T-[0-9]+$` |
| `values` | the allowed values of an `enum` |
| `description` | shown by `promptgate endpoints show` |

Variables not declared by the endpoint are rejected, and every problem of
a request is reported at once (`priority must be one of low, normal,
high; body is required`). Checking the variables of a request takes about
0.6 µs, rendering a 2 KB prompt about 1 µs.

## Versions

Every endpoint has a version: the first 12 hex digits of a SHA-256 over
its whole definition. Any change — prompt, model, a parameter, a
variable — gives a new version; reformatting the YAML does not.

## Keys

`keys.<n>.endpoints` (or `promptgate keys create app --endpoint
summarize-ticket`) restricts a `pg_` key to these endpoints; without it a
key may call every endpoint.

## Command line

```
promptgate endpoints list [--json]     # name, model, variables, version, status, source file
promptgate endpoints show <name>       # prompts, variables, parameters
promptgate validate                    # also compiles every template
```
