// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// install.promptgate.dev (and promptgate.sh, see short.js): serves the
// release bucket (R2) as its custom domain did — ETag, Last-Modified, Cache-Control, ranges, HEAD,
// conditional requests — and counts downloads per day in D1. The count
// is written after the answer (waitUntil); when it fails the download
// isn't affected.

import { channel, counts, describe } from "./count.js";
import { latestVersion } from "./latest.js";
import { SHORT_HOSTS, short } from "./short.js";

export default {
  async fetch(request, env, ctx) {
    if (request.method !== "GET" && request.method !== "HEAD") {
      return new Response("method not allowed", { status: 405, headers: { allow: "GET, HEAD" } });
    }
    const url = new URL(request.url);
    // A script piped into a shell must not travel unencrypted.
    if (url.protocol === "http:") {
      url.protocol = "https:";
      return Response.redirect(url.href, 301);
    }
    let key = decodeURIComponent(url.pathname.replace(/^\/+/, "")) || "install.sh";
    if (SHORT_HOSTS.has(url.hostname)) {
      const s = short(request);
      if (s instanceof Response) return s;
      key = s;
    }
    const res = await serve(request, env, key);
    if (counts(request.method, res.status, request.headers.get("range"))) {
      ctx.waitUntil(record(env, request, "/" + key).catch(() => {}));
    }
    return res;
  },
};

async function serve(request, env, key) {
  if (request.method === "HEAD") {
    const head = await env.BUCKET.head(key);
    if (!head) return new Response(null, { status: 404 });
    const h = headers(head);
    h.set("content-length", String(head.size));
    return new Response(null, { status: 200, headers: h });
  }
  const range = parseRange(request.headers.get("range"));
  const obj = await env.BUCKET.get(key, { onlyIf: request.headers, range });
  if (!obj) return new Response("not found", { status: 404 });
  const h = headers(obj);
  if (!("body" in obj) || !obj.body) {
    return new Response(null, { status: 304, headers: h }); // a precondition held: not modified
  }
  if (range && obj.range) {
    const start = obj.range.offset ?? obj.size - obj.range.suffix;
    const length = obj.range.length ?? obj.size - start;
    h.set("content-range", `bytes ${start}-${start + length - 1}/${obj.size}`);
    h.set("content-length", String(length));
    return new Response(obj.body, { status: 206, headers: h });
  }
  h.set("content-length", String(obj.size));
  return new Response(obj.body, { status: 200, headers: h });
}

function headers(obj) {
  const h = new Headers();
  obj.writeHttpMetadata(h);
  h.set("etag", obj.httpEtag);
  h.set("last-modified", obj.uploaded.toUTCString());
  h.set("accept-ranges", "bytes");
  return h;
}

// parseRange reads "bytes=a-b", "bytes=a-" and "bytes=-n"; anything
// else is a full GET.
export function parseRange(v) {
  const m = /^bytes=(\d*)-(\d*)$/.exec(v || "");
  if (!m || (m[1] === "" && m[2] === "")) return undefined;
  if (m[1] === "") return { suffix: Number(m[2]) };
  const offset = Number(m[1]);
  return m[2] === "" ? { offset } : { offset, length: Number(m[2]) - offset + 1 };
}

// record adds one download to today's count.
async function record(env, request, path) {
  const d = describe(path);
  if (d.version === "latest" && d.product === "promptgate") d.version = await latestVersion(env.BUCKET);
  if (d.version === "latest" && d.product === "desktop") d.version = await latestVersion(env.BUCKET, Date.now(), "desktop/version.json");
  const day = new Date().toISOString().slice(0, 10);
  const country = (request.cf && request.cf.country) || "";
  await env.DB.prepare(
    `INSERT INTO downloads (day, product, version, file, kind, platform, channel, country, count)
     VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1)
     ON CONFLICT (day, product, version, file, channel, country) DO UPDATE SET count = count + 1`,
  ).bind(day, d.product, d.version, d.file, d.kind, d.platform, channel(request.headers.get("user-agent")), country).run();
}
