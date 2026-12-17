# Releasing (maintainers)

Releases are cut by pushing a tag; nothing is uploaded on ordinary pushes.

Before tagging, check macOS and Windows: they don't run on every push
(their runners cost 10× and 2× Linux minutes), so run them by hand and
wait for green:

```bash
gh workflow run platforms.yml
gh run watch "$(gh run list --workflow platforms.yml --limit 1 --json databaseId -q '.[0].databaseId')"
```

Then rename `## [Unreleased]` in `CHANGELOG.md` to the version
and date. `CHANGELOG.md` keeps the unreleased changes and the latest
release; when a release is cut, the one before moves to
`docs/changelog/<minor>.md`, so the file stays short — earlier when the
unreleased changes alone need the room. (GoReleaser's own release notes
come from the commit log.)

Add the release to the top of `docs/releases.yaml` too: a one-line
`headline` for the banner on promptgate.dev, a `title` and one to four
short `items` for its changelog page. The release publishes the file as
`releases.json` and the headline in `version.json`; the site reads both
on every page view, so a release needs no deploy of the site. A tag
without an entry fails the release, and `go test ./tools/releaselayout`
fails when the CHANGELOG names a version the file doesn't.

```bash
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
```

`.github/workflows/release.yml` then:

1. writes the SBOM (`tools/gensbom`, CycloneDX 1.6, `sbom/promptgate.cdx.json`)
   and the config file's JSON Schema (`tools/configschema`,
   `sbom/promptgate.schema.json`), and builds all six platforms with
   GoReleaser (`.goreleaser.yaml`),
2. signs `checksums.txt` — the binaries, the SBOM and the schema — with
   the Ed25519 release key (`tools/signrelease`),
3. pushes the multi-arch image to `ghcr.io/promptgate-ai/promptgate`,
4. assembles the bucket layout (`tools/releaselayout`) and uploads it to
   Cloudflare R2 behind `install.promptgate.dev` (`scripts/publish-r2.sh`):
   the immutable `<tag>/` folder first, then `latest/`, the install
   scripts, `releases.json`, and `version.json` last. A published tag is
   never overwritten. The schema goes to `schema.promptgate.dev`
   (`scripts/publish-schema.sh`, bucket `promptgate-schema`):
   `<tag>/config.json`, then `config.json` for the latest release
   (prereleases leave it).
5. writes the Homebrew cask (`scripts/cask.sh`) into
   `promptgate-ai/homebrew-tap` — last, so it never points at binaries
   that aren't uploaded yet; prereleases skip it.

Every upload is retried up to five times with a growing pause, since R2
times out now and then. If the job still stops half way, re-run it in
GitHub Actions: the build is reproducible (file dates from the commit),
so it produces the same files, the GitHub release takes them again, and
`publish-r2.sh` skips what is already in the version folder with the
same SHA-256 (recorded with each upload) and uploads the rest. A file
there with different content is refused, and once `version.json` names
the tag the release counts as published and nothing is uploaded again.

Every push runs the same pipeline as a dry run (snapshot build, throwaway
key, upload printed not executed, `.github/workflows/dry-run.yml`) and
installs the result with `install.sh` on Linux. `platforms.yml` runs the
tests and installers (`install.sh` / `install.ps1`) on macOS and Windows
nightly when `main` changed, and on demand.

## Repository settings

| kind | name | content |
|---|---|---|
| secret | `PROMPTGATE_SIGNING_KEY` | base64 Ed25519 private key (offline backup required) |
| secret | `R2_ACCOUNT_ID` | Cloudflare account id |
| secret | `R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` | R2 API token, Object Read & Write on the bucket |
| variable | `R2_BUCKET` | bucket name |
| secret | `HOMEBREW_TAP_KEY` | private SSH key whose public half is a deploy key with write access on `promptgate-ai/homebrew-tap`; the last step writes the cask with it (`scripts/cask.sh`) |

The public half of the signing key is `internal/update/release.pub`;
rotating the key requires a release built with the new public key before
the old private key is retired.

## Cloudflare

R2 bucket with public access through the custom domain
`install.promptgate.dev`. Everything in it — binaries, `version.json` and
the install scripts — is uploaded by the release workflow; nothing is
copied by hand.

A worker (`deploy/install-worker`) runs as a route in front of the
custom domain: it serves the bucket unchanged — ETag, caching headers,
ranges, conditional requests — and counts downloads per day in the D1
database `promptgate-downloads` (product, version, file, platform,
channel, country; no IP, no User-Agent). The count is written after the
response; if it fails, the download isn't affected. It also serves
`install.sh` for `/`, so `curl -fsSL https://install.promptgate.dev | sh`
works. Removing the route serves the bucket directly again.

- Deploy: `cd deploy/install-worker && wrangler deploy` (schema:
  `wrangler d1 execute promptgate-downloads --remote --file schema.sql`)
- Tests: `node --test deploy/install-worker/test/*.test.js` (CI runs them)
- Numbers: `node deploy/install-worker/stats.mjs [days]` — by version,
  channel, platform, country and day, plus GitHub's per-release asset
  counts for promptgate and pgfuzz

## Docs site

[docs.promptgate.dev](https://docs.promptgate.dev) is built from this
`docs/` directory, `CHANGELOG.md` and the pgfuzz README. After a release,
run `npm run sync` in the docs site repository (`promptgate-ai/docs`),
commit the generated pages and push a tag there to deploy. Adding a doc
also means adding it to a sidebar group in its `scripts/sync-docs.mjs`;
the sync fails until it is listed.
