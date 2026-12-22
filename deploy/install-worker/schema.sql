-- Copyright © 2026 Akyros Labs LLC. All rights reserved.
-- SPDX-License-Identifier: BUSL-1.1
--
-- Download counts per day: no IP address, no User-Agent, nothing that
-- identifies a person — product, version, file, how it was fetched and
-- the country.
CREATE TABLE IF NOT EXISTS downloads (
  day      TEXT    NOT NULL,           -- UTC, 2026-12-03
  product  TEXT    NOT NULL,           -- promptgate | pgfuzz | desktop (the Mac app)
  version  TEXT    NOT NULL,           -- v0.12.2, latest, '' for root files
  file     TEXT    NOT NULL,
  kind     TEXT    NOT NULL,           -- binary | package | app | script | manifest | checksums | sbom | other
  platform TEXT    NOT NULL,           -- linux/amd64 …, unix, windows, ''
  channel  TEXT    NOT NULL,           -- script | homebrew | update | browser | automation | other
  country  TEXT    NOT NULL,           -- two letters, from Cloudflare
  count    INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day, product, version, file, channel, country)
);
