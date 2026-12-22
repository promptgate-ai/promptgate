// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// The release latest/ stands for, so a download from latest/ is counted
// under its real version: read from version.json in the bucket, kept for
// a minute per isolate. A release uploads version.json after latest/, so
// for at most that minute a download may count under the release before.

const TTL = 60 * 1000;
const cached = new Map(); // manifest key -> { at, version }

// latestVersion reads the release a manifest names: version.json for
// promptgate, desktop/version.json for the Mac app ("0.1.0", no v).
export async function latestVersion(bucket, now = Date.now(), key = "version.json") {
  const hit = cached.get(key);
  if (hit && now - hit.at < TTL) return hit.version;
  let version = "latest";
  try {
    const obj = await bucket.get(key);
    const v = obj ? JSON.parse(await obj.text()).version : "";
    if (/^v?\d+\.\d+\.\d+/.test(v || "")) version = v;
  } catch {
    // unreadable: count it as "latest", as before
  }
  cached.set(key, { at: now, version });
  return version;
}

export function resetLatest() {
  cached.clear();
}
