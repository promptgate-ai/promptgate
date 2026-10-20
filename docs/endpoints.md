# AI Gateway endpoints

An endpoint is a named prompt. You own the system prompt, the template,
the model and its parameters in the config; apps only send the values
that change, as typed variables. Apps call `summarize-ticket` instead of
hard-coding prompts and model ids, and you change the prompt or the model
without touching an app.

Every endpoint request runs through the same pipeline as any other
request: keys, [end users](users.md), [guardrails](guardrails.md),
[rate limits](limits.md), [budgets](budgets.md), fallback and the request
log.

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
| `input_schema` | — | a JSON Schema for the variables object instead of `variables`, see [schemas](#schemas) |
| `output_schema` | — | a JSON Schema the answer must match, see [schemas](#schemas) |
| `output_retries` | `0` | ask again after an answer that doesn't match (0–3) |
| `stream` | `true` (`false` with `output_schema`) | whether clients may stream the answer |
| `disabled` | `false` | answer 404 without deleting the endpoint |

Names are lowercase letters, digits, `-` and `_` (at most 64): they become
part of URLs. Files are read like the config, strictly and with
`${ENV}` references expanded (`$$` for a literal `$`).

## Calling an endpoint

Two ways, both answered like OpenAI Chat Completions (or Anthropic
Messages on `/v1/messages`), streamed when the client asks:

```bash
curl http://127.0.0.1:7878/gw/summarize-ticket \
  -H "Authorization: Bearer $PROMPTGATE_KEY" \
  -d '{"variables": {"priority": "high", "body": "Login fails since 9:00"}}'
```

Any OpenAI or Anthropic SDK can call an endpoint as a model named
`endpoint:<name>`; variables travel as an extra body field:

```python
client = OpenAI(base_url="http://127.0.0.1:7878/v1", api_key=PROMPTGATE_KEY)
client.chat.completions.create(
    model="endpoint:summarize-ticket", messages=[],
    extra_body={"variables": {"priority": "high", "body": ticket}},
)
```

- The endpoint's model, parameters and prompts replace the client's. A
  client value survives only for parameters in `client_params`; fields
  the endpoint doesn't set (`tools`, `response_format`, `user`, …) pass
  through.
- Endpoints with variables take `variables`, not `messages` (an empty
  `messages: []` is fine, SDKs require it). Endpoints without variables
  take `messages`, not `variables`.
- `stream: true` on an endpoint with `stream: false` is refused (400)
  instead of silently answered unstreamed.
- The response header `X-PromptGate-Endpoint-Version` names the version
  that answered.
- `/gw` is the default mount; `surfaces.ai_gateway.mount` moves it
  (restart to apply).

| status | when |
|---|---|
| 400 | invalid variables or a variables object that breaks `input_schema` (all problems listed), variables vs. messages mixed up, streaming not allowed, `endpoint:` on a non-chat route |
| 403 | the key's `endpoints:` doesn't include it |
| 404 | no such endpoint, or `disabled: true` |
| 502 | the answer doesn't match `output_schema` (after `output_retries`) |
| 402, 422, 429 | budget, guardrail, rate limit — as for every request |

## Limits, budgets and guardrails per endpoint

```yaml
limits:
  endpoints: { summarize-ticket: 120/m }
budgets:
  endpoints: { "*": { monthly_usd: 50 } }      # every endpoint on its own counter
guardrails:
  endpoints:
    summarize-ticket: { pii: { action: redact } }
```

Endpoint guardrails override the alias's and are overridden by the
key's. `promptgate logs --endpoint <name>`, `promptgate stats --by
endpoint` and `promptgate budgets` show endpoints; the console line ends
in `endpoint=<name>`.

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

## Schemas

`output_schema` makes the answer machine-readable and checked:

```yaml
output_schema: schemas/summary.json   # a file next to the config, or inline YAML
output_retries: 1
```

- On OpenAI-format requests PromptGate asks for it with
  `response_format: {type: json_schema, …}` (unless `params` or the
  client set a `response_format`). Anthropic-format requests and
  providers without structured output are checked all the same.
- Every answer is checked before the client sees it: the text of
  `choices[0].message.content` (Anthropic: the text blocks), with a
  Markdown code fence around it removed. A mismatch is asked again up
  to `output_retries` times and is otherwise a **502** naming every
  problem (`/priority: must be one of ["low","normal","high"]`). Each
  attempt is a row in the request log with its cost.
- An answer checked as a whole can't be streamed: such endpoints refuse
  `stream: true`. Provider errors pass through unchecked.

`input_schema` replaces `variables` when the input is more than flat
values: nested objects, arrays, `oneOf`. The client's `variables` object
is checked against it (400 listing every problem), and each top-level
property can be used as a placeholder — strings as they are, anything
else as compact JSON.

Schema files are read when the config loads; after editing one, reload
(save the config or send SIGHUP).

The supported keywords are listed in [JSON Schema](json-schema.md).

## Routes

Routes send a request to another model when conditions hold — long
input to a model with a bigger context, VIP keys to a better model,
cheaper models once the budget runs low:

```yaml
routes:                       # tried in order, the first match wins
  - name: long-input
    when: { input_tokens: { gt: 8000 } }
    use: { model: "openai:gpt-4.1-mini" }
  - name: vip
    when: { keys: [enterprise], vars: { priority: { eq: high } } }
    use: { model: claude-sonnet, params: { temperature: 0 } }
  - name: budget-tight
    when: { monthly_spend_pct: { gte: 80 } }
    use: { model: fast }
  - name: nightly
    when: { time_of_day: { between: ["22:00", "06:00"] }, weekdays: [mon, tue, wed, thu, fri] }
    use: { model: "groq:llama-3.3-70b-versatile" }
```

| condition | holds when |
|---|---|
| `input_tokens` | the prompt (messages + system), estimated as characters / 4, compares: `gt`, `gte`, `lt`, `lte`, `eq` |
| `messages` | the number of messages compares |
| `monthly_spend_pct` | the endpoint's spend this month, in % of its monthly budget (USD, else tokens), compares; never without such a budget |
| `stream` | the client streams (`true`) or not |
| `time_of_day` | the time in `budgets.timezone` is in `between: [from, to)`; past midnight wraps |
| `weekdays` | the day in `budgets.timezone` is one of `mon` … `sun` |
| `keys`, `users` | the `pg_` key / [end user](users.md) is one of these |
| `vars.<name>` | the variable's value `eq` a text, is `in` a list, or `matches` a regular expression |

All set conditions must hold; a route without `when` always does.
`use.model` is an alias or `provider:model`; `use.params` are set over
the endpoint's (and the client's). Routes are compiled at load, and
they act before the provider is chosen, so rate limits, budgets,
guardrails and fallbacks follow the model the route picked. The route
that matched is logged (`promptgate logs` shows `route=…`).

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
