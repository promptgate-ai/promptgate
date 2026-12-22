// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// Download counts of PromptGate and pgfuzz: install.promptgate.dev (the
// worker's D1 database; wrangler logged in to the Akyros Labs account)
// and the GitHub release assets (gh logged in).
//
//   node deploy/install-worker/stats.mjs [days]      # default 30

import { execFileSync } from "node:child_process";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";

const days = process.argv[2] ?? "30";
if (!/^\d+$/.test(days)) {
  console.error("stats: days must be a number");
  process.exit(1);
}
const cwd = dirname(fileURLToPath(import.meta.url));
const since = `day >= date('now', '-${days} days')`;
const installs = `kind IN ('binary','package','app') AND ${since}`;

function query(sql) {
  const out = execFileSync("wrangler", ["d1", "execute", "promptgate-downloads", "--remote", "--json", "--command", sql],
    { cwd, encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
  return JSON.parse(out)[0].results;
}

function table(title, rows) {
  console.log(`\n${title}`);
  if (rows.length === 0) {
    console.log("  (none)");
    return;
  }
  const cols = Object.keys(rows[0]);
  const w = cols.map((c) => Math.max(c.length, ...rows.map((r) => String(r[c] || "-").length)));
  const line = (vals) => "  " + vals.map((v, i) => (typeof v === "number" ? String(v).padStart(w[i]) : String(v || "-").padEnd(w[i]))).join("  ");
  console.log(line(cols));
  for (const r of rows) console.log(line(cols.map((c) => r[c])));
}

console.log(`install.promptgate.dev, last ${days} days (binaries, packages and the Mac app; a download, not a person)`);
table("By product and version", query(`SELECT product, version, SUM(count) AS downloads FROM downloads WHERE ${installs} GROUP BY product, version ORDER BY product, version DESC`));
table("By how they were fetched", query(`SELECT product, channel, SUM(count) AS downloads FROM downloads WHERE ${installs} GROUP BY product, channel ORDER BY downloads DESC`));
table("By platform", query(`SELECT product, platform, SUM(count) AS downloads FROM downloads WHERE ${installs} GROUP BY product, platform ORDER BY downloads DESC`));
table("By country", query(`SELECT country, SUM(count) AS downloads FROM downloads WHERE ${installs} GROUP BY country ORDER BY downloads DESC LIMIT 15`));
table("Install script runs and update checks", query(`SELECT file, channel, SUM(count) AS requests FROM downloads WHERE kind IN ('script','manifest') AND ${since} GROUP BY file, channel ORDER BY requests DESC`));
table("Per day", query(`SELECT day, SUM(count) AS downloads FROM downloads WHERE ${installs} GROUP BY day ORDER BY day`));

// GitHub keeps its own count per release asset, since the release.
for (const repo of ["promptgate-ai/promptgate", "promptgate-ai/pgfuzz"]) {
  try {
    const out = execFileSync("gh", ["api", `repos/${repo}/releases`, "--paginate", "-q",
      ".[] | {tag: .tag_name, downloads: ([.assets[] | select(.name | test(\"checksums|cdx\") | not) | .download_count] | add // 0)}"],
      { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
    table(`GitHub release assets, ${repo} (all time)`, out.trim().split("\n").filter(Boolean).map((l) => JSON.parse(l)));
  } catch {
    console.log(`\nGitHub release assets, ${repo}: gh not available`);
  }
}
