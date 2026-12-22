// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1

import assert from "node:assert/strict";
import { test } from "node:test";

import { channel, counts, describe } from "../src/count.js";
import worker, { parseRange } from "../src/index.js";
import { latestVersion, resetLatest } from "../src/latest.js";

test("describe", () => {
  assert.deepEqual(describe("/v0.12.2/promptgate-linux-amd64"),
    { product: "promptgate", version: "v0.12.2", file: "promptgate-linux-amd64", kind: "binary", platform: "linux/amd64" });
  assert.deepEqual(describe("/pgfuzz/v0.2.0/pgfuzz_v0.2.0_darwin_arm64.tar.gz"),
    { product: "pgfuzz", version: "v0.2.0", file: "pgfuzz_v0.2.0_darwin_arm64.tar.gz", kind: "binary", platform: "darwin/arm64" });
  assert.equal(describe("/install.sh").kind, "script");
  assert.equal(describe("/version.json").kind, "manifest");
  assert.equal(describe("/latest/checksums.txt.sig").kind, "checksums");
  assert.equal(describe("/v0.12.2/promptgate.cdx.json").kind, "sbom");
  assert.equal(describe("/v0.12.2/promptgate_0.12.2_amd64.deb").kind, "package");
  for (const [f, want] of [["/latest/promptgate_arm64.deb", "linux/arm64"], ["/latest/promptgate.x86_64.rpm", "linux/amd64"],
    ["/v0.12.2/promptgate-0.12.2-1.aarch64.rpm", "linux/arm64"], ["/latest/promptgate_x86_64.apk", "linux/amd64"]]) {
    assert.deepEqual([describe(f).kind, describe(f).platform], ["package", want], f);
  }
});

test("the Mac app under desktop/", () => {
  assert.deepEqual(describe("/desktop/0.1.0/PromptGate-0.1.0.dmg"),
    { product: "desktop", version: "0.1.0", file: "PromptGate-0.1.0.dmg", kind: "app", platform: "darwin/universal" });
  assert.deepEqual([describe("/desktop/latest/PromptGate.dmg").version, describe("/desktop/latest/PromptGate.dmg").kind], ["latest", "app"]);
  assert.deepEqual([describe("/desktop/appcast.xml").product, describe("/desktop/appcast.xml").kind], ["desktop", "manifest"]);
  assert.equal(describe("/desktop/0.1.0/SHA256SUMS").kind, "checksums");
  assert.equal(channel("PromptGate/21 Sparkle/2.10.1"), "update");
});

test("desktop/latest/ is counted under the app's release", async () => {
  resetLatest();
  const e = env({ "desktop/latest/PromptGate.dmg": "DMG", "desktop/version.json": JSON.stringify({ version: "0.1.0", build: "21" }),
    "version.json": JSON.stringify({ version: "v0.12.3" }) });
  await fetchVia(e, "/desktop/latest/PromptGate.dmg", { headers: { "user-agent": "Mozilla/5.0 (Macintosh)" } });
  assert.deepEqual(e.rows[0].slice(1, 7), ["desktop", "0.1.0", "PromptGate.dmg", "app", "darwin/universal", "browser"]);
  resetLatest();
});

test("channel", () => {
  for (const [ua, want] of [["promptgate-updater", "update"], ["Homebrew/4.6.0 (Macintosh; arm64 Mac OS X 15.6)", "homebrew"],
    ["curl/8.7.1", "script"], ["Wget/1.21.4", "script"], ["Mozilla/5.0 (Windows NT 10.0; Win64; x64) WindowsPowerShell/5.1", "script"],
    ["Mozilla/5.0 (Macintosh) Safari/605", "browser"], ["Go-http-client/2.0", "automation"], ["", "other"]]) {
    assert.equal(channel(ua), want, ua);
  }
});

test("counts", () => {
  assert.ok(counts("GET", 200, null));
  assert.ok(counts("GET", 206, "bytes=0-1023"));
  assert.ok(!counts("GET", 206, "bytes=1024-"));
  assert.ok(!counts("HEAD", 200, null));
  assert.ok(!counts("GET", 304, null) && !counts("GET", 404, null));
});

test("parseRange", () => {
  assert.deepEqual(parseRange("bytes=0-99"), { offset: 0, length: 100 });
  assert.deepEqual(parseRange("bytes=100-"), { offset: 100 });
  assert.deepEqual(parseRange("bytes=-50"), { suffix: 50 });
  assert.equal(parseRange("bytes=-"), undefined);
  assert.equal(parseRange("items=0-1"), undefined);
});

// A bucket and database in memory, as the Workers runtime hands them over.
function env(objects) {
  const rows = [];
  const obj = (key, data, range) => {
    const body = range ? data.slice(range.offset ?? data.length - range.suffix, range.length ? (range.offset + range.length) : undefined) : data;
    return {
      size: data.length, httpEtag: `"e-${key}"`, uploaded: new Date(0), body: new Blob([body]).stream(),
      range: range && { offset: range.offset ?? data.length - range.suffix, length: body.length },
      writeHttpMetadata: (h) => h.set("cache-control", "public, max-age=60"),
      text: async () => data,
    };
  };
  return {
    rows,
    BUCKET: {
      head: async (key) => (key in objects ? { ...obj(key, objects[key]), body: undefined } : null),
      get: async (key, opts) => {
        if (!(key in objects)) return null;
        if (opts?.onlyIf?.get("if-none-match") === `"e-${key}"`) return { ...obj(key, objects[key]), body: undefined };
        return obj(key, objects[key], opts?.range);
      },
    },
    DB: { prepare: () => ({ bind: (...args) => ({ run: async () => rows.push(args) }) }) },
  };
}

async function fetchVia(e, path, init = {}) {
  const waits = [];
  const res = await worker.fetch(new Request("https://install.promptgate.dev" + path, init), e, { waitUntil: (p) => waits.push(p) });
  await Promise.all(waits);
  return res;
}

test("serves and counts", async () => {
  const e = env({ "v0.12.2/promptgate-linux-amd64": "BINARY-0123456789", "install.sh": "#!/bin/sh" });
  let res = await fetchVia(e, "/v0.12.2/promptgate-linux-amd64", { headers: { "user-agent": "curl/8.7.1" } });
  assert.equal(res.status, 200);
  assert.equal(await res.text(), "BINARY-0123456789");
  assert.equal(res.headers.get("etag"), `"e-v0.12.2/promptgate-linux-amd64"`);
  assert.equal(res.headers.get("cache-control"), "public, max-age=60");
  assert.deepEqual(e.rows[0].slice(1, 7), ["promptgate", "v0.12.2", "promptgate-linux-amd64", "binary", "linux/amd64", "script"]);

  res = await fetchVia(e, "/v0.12.2/promptgate-linux-amd64", { headers: { range: "bytes=7-" } });
  assert.equal(res.status, 206);
  assert.equal(res.headers.get("content-range"), "bytes 7-16/17");
  assert.equal(await res.text(), "0123456789");
  assert.equal(e.rows.length, 1, "a later range is not another download");

  res = await fetchVia(e, "/v0.12.2/promptgate-linux-amd64", { headers: { "if-none-match": `"e-v0.12.2/promptgate-linux-amd64"` } });
  assert.equal(res.status, 304);
  res = await fetchVia(e, "/v0.12.2/promptgate-linux-amd64", { method: "HEAD" });
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("content-length"), "17");
  assert.equal((await fetchVia(e, "/nope")).status, 404);
  assert.equal((await fetchVia(e, "/x", { method: "POST" })).status, 405);
  assert.equal(await (await fetchVia(e, "/")).text(), "#!/bin/sh");
  assert.equal(e.rows.length, 2);
});

test("a failing count doesn't fail the download", async () => {
  const e = env({ "install.sh": "#!/bin/sh" });
  e.DB = { prepare: () => { throw new Error("D1 down"); } };
  const res = await fetchVia(e, "/install.sh");
  assert.equal(res.status, 200);
  assert.equal(await res.text(), "#!/bin/sh");
});

test("latest/ is counted under the release it holds", async () => {
  resetLatest();
  const e = env({ "latest/promptgate-linux-amd64": "BIN", "version.json": JSON.stringify({ version: "v0.12.2" }) });
  await fetchVia(e, "/latest/promptgate-linux-amd64");
  assert.equal(e.rows[0][2], "v0.12.2");
  resetLatest();
  let reads = 0;
  const bucket = { get: async () => { reads++; return { text: async () => "{not json" }; } };
  assert.equal(await latestVersion(bucket, 0), "latest");
  await latestVersion(bucket, 30e3);
  assert.equal(reads, 1, "cached for a minute");
  resetLatest();
});

test("promptgate.sh serves the install scripts, browsers go to the install page", async () => {
  const e = env({ "install.sh": "#!/bin/sh", "install.ps1": "# ps" });
  const at = (path, init) => worker.fetch(new Request("https://promptgate.sh" + path, init), e, { waitUntil: () => {} });
  assert.equal(await (await at("/", { headers: { "user-agent": "curl/8.7.1" } })).text(), "#!/bin/sh");
  assert.equal(await (await at("/ps1")).text(), "# ps");
  assert.equal(await (await at("/install.sh/")).text(), "#!/bin/sh");
  let res = await at("/", { headers: { accept: "text/html,application/xhtml+xml" } });
  assert.equal(res.status, 302);
  assert.equal(res.headers.get("location"), "https://promptgate.dev/install");
  res = await at("/v0.12.2/promptgate-linux-amd64");
  assert.equal(res.status, 301, "only the scripts live here");
});

test("plain http is sent to https", async () => {
  const res = await worker.fetch(new Request("http://promptgate.sh/"), env({}), { waitUntil: () => {} });
  assert.equal(res.status, 301);
  assert.equal(res.headers.get("location"), "https://promptgate.sh/");
});
