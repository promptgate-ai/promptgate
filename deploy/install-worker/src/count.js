// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// What a request to install.promptgate.dev is, for the download counts:
// which product and version, which file, for which platform, and how it
// was fetched. Nothing about who fetched it is kept but the country.

// describe reads a path: /v0.12.2/promptgate-linux-amd64,
// /latest/checksums.txt, /pgfuzz/v0.2.0/pgfuzz_v0.2.0_darwin_arm64.tar.gz,
// /desktop/0.1.0/PromptGate-0.1.0.dmg (the Mac app), /install.sh,
// /version.json.
export function describe(path) {
  let product = "promptgate";
  let rest = path.replace(/^\/+/, "");
  for (const p of ["pgfuzz", "desktop"]) {
    if (rest.startsWith(p + "/")) {
      product = p;
      rest = rest.slice(p.length + 1);
    }
  }
  const parts = rest.split("/");
  let version = "";
  let file = parts[parts.length - 1] || "";
  if (parts.length >= 2) {
    version = parts[0];
  }
  return { product, version, file, kind: kind(file), platform: platform(file) };
}

// kind says what a file is: a binary or archive people install, or the
// files around it.
export function kind(file) {
  if (file === "version.json" || file === "appcast.xml") return "manifest"; // appcast: the Mac app's Sparkle feed
  if (file === "install.sh" || file === "install.ps1") return "script";
  if (file.startsWith("checksums.txt") || file === "SHA256SUMS") return "checksums";
  if (file.endsWith(".cdx.json")) return "sbom";
  if (/\.(deb|rpm|apk)$/.test(file)) return "package";
  if (/^(promptgate|pgfuzz)[-_]/.test(file)) return "binary";
  if (/\.dmg$/.test(file)) return "app";
  return "other";
}

// platform finds os/arch in a file name: promptgate-linux-amd64,
// pgfuzz_v0.2.0_darwin_arm64.tar.gz, Linux packages in each format's
// own arch names (promptgate_arm64.deb, promptgate.x86_64.rpm,
// promptgate_0.12.2_aarch64.apk), install.ps1 (windows).
export function platform(file) {
  const m = file.match(/(linux|darwin|windows)[-_](amd64|arm64)/);
  if (m) return m[1] + "/" + m[2];
  const p = file.match(/[._](amd64|arm64|x86_64|aarch64)\.(deb|rpm|apk)$/);
  if (p) return "linux/" + ({ x86_64: "amd64", aarch64: "arm64" }[p[1]] || p[1]);
  if (file === "install.ps1") return "windows";
  if (file === "install.sh") return "unix";
  if (/\.dmg$/.test(file)) return "darwin/universal"; // the Mac app runs on both
  return "";
}

// channel says how a file was fetched, from the User-Agent.
export function channel(ua) {
  const u = (ua || "").toLowerCase();
  if (u.startsWith("promptgate-updater")) return "update";
  if (u.includes("sparkle/")) return "update"; // the Mac app updating itself
  if (u.includes("homebrew")) return "homebrew";
  if (u.startsWith("curl/") || u.startsWith("wget/")) return "script";
  if (u.includes("powershell") || u.includes("windowspowershell")) return "script";
  if (u.includes("github-actions") || u.includes("go-http-client")) return "automation";
  if (u.includes("mozilla/")) return "browser";
  return "other";
}

// counts reports whether a response is a download to count: a full GET,
// or the first part of one fetched in ranges.
export function counts(method, status, range) {
  if (method !== "GET") return false;
  if (status === 200) return true;
  return status === 206 && /^bytes=0-/.test(range || "");
}
