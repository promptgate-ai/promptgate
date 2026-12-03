# Contributing to PromptGate

Thanks for helping. Bug reports, guardrail misses, docs fixes and code
are all welcome.

## Before you start

- **Bugs and guardrail misses:** open an issue with the version
  (`promptgate version`), the config (keys and secrets removed) and the
  request that shows it. For a security problem, write to
  security@promptgate.dev instead ([SECURITY.md](SECURITY.md)).
- **Larger changes:** open an issue first and describe what you want to
  change and why, so we can agree on the approach before you write it.

## The Contributor License Agreement

PromptGate is source-available under the Business Source License 1.1,
and each version becomes Apache 2.0 four years after its release. To
keep that possible, every contribution needs a signed
[Contributor License Agreement](CLA.md): you keep the copyright to what
you wrote and grant Akyros Labs the rights to use and license it. The
CLA Assistant asks you on your first pull request; it takes a minute.

## Building and checking

You need Go (the version in `go.mod`); nothing else. Before you push:

```bash
gofmt -l .                       # prints nothing
go vet ./... && GOOS=windows go vet ./...
go test ./...
scripts/check-files.sh           # file length and license headers
go run ./tools/gennotices -check # third-party notices up to date
go run ./tools/genapiref -check  # Management API reference up to date
shellcheck -s sh scripts/*.sh
```

Changes to guardrails, the MCP or API Gateway or the request path also
run the quality gate, which needs a checkout of
[pgfuzz](https://github.com/promptgate-ai/pgfuzz) next to this one:

```bash
PGFUZZ_OUT=/tmp/gate.json scripts/pgfuzz-gate.sh
```

## How the code is written

- **No file over 300 lines**, docs included (`scripts/check-files.sh`).
  Split by what the parts do.
- **Every Go file starts with the license header:**

  ```go
  // Copyright © 2026 Akyros Labs LLC. All rights reserved.
  // SPDX-License-Identifier: BUSL-1.1
  ```

- **Tests for everything you change**, next to the code. Tests use a
  temporary `HOME` and never touch your real config.
- **Few dependencies.** PromptGate is used where every module has to be
  reviewed; prefer the standard library and ask in the issue before
  adding a module.
- **The request path is measured.** If your change touches it, say what
  it costs (`go test -bench`, or the setup in `bench/`).
- **English** in code, comments, docs and commit messages. Comments say
  why, not what.

## Docs and changelog

A change users can see comes with its docs (`docs/`, written as plain
Markdown, one topic per page, opening with what the feature does) and a
line in `CHANGELOG.md` under *Unreleased*. New docs pages are added to
the sidebar of the docs site by a maintainer.

## Pull requests

- One topic per pull request; a short description of what and why.
- CI must be green: the same checks as above, on Linux; macOS and
  Windows run before each release.
- A maintainer reviews it, may push small fixes to your branch, and
  merges with a squash.
