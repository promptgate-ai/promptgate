// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// The release latest/ stands for, so a download from latest/ is counted
// under its real version: read from version.json in the bucket, kept for
// a minute per isolate. A release uploads version.json after latest/, so
// for at most that minute a download may count under the release before.

const TTL = 60 * 1000;
let cached = null; // { at, version }

export async function latestVersion(bucket, now = Date.now()) {
  if (cached && now - cached.at < TTL) return cached.version;
  let version = "latest";
  try {
    const obj = await bucket.get("version.json");
    const v = obj ? JSON.parse(await obj.text()).version : "";
    if (/^v\d+\.\d+\.\d+/.test(v || "")) version = v;
  } catch {
    // unreadable: count it as "latest", as before
  }
  cached = { at: now, version };
  return version;
}

export function resetLatest() {
  cached = null;
}
