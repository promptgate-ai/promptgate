// Copyright © 2026 Akyros Labs LLC. All rights reserved.
// SPDX-License-Identifier: BUSL-1.1
//
// promptgate.sh, the short address for the install scripts:
//
//   curl -fsSL https://promptgate.sh | sh      → install.sh
//   irm https://promptgate.sh/ps1 | iex        → install.ps1
//
// It serves only these two; install.promptgate.dev stays the home of
// every release. A browser (it asks for HTML) is sent to the install
// page instead of being shown a script.

export const SHORT_HOSTS = new Set(["promptgate.sh", "www.promptgate.sh"]);
const INSTALL_PAGE = "https://promptgate.dev/install";

// short returns the bucket key to serve for a request to promptgate.sh,
// or a Response when there is nothing to serve.
export function short(request) {
  const url = new URL(request.url);
  const path = url.pathname.replace(/\/+$/, "") || "/";
  const key = { "/": "install.sh", "/install.sh": "install.sh", "/ps1": "install.ps1", "/install.ps1": "install.ps1" }[path];
  if (!key || (request.headers.get("accept") || "").includes("text/html")) {
    return Response.redirect(INSTALL_PAGE, key ? 302 : 301);
  }
  return key;
}
