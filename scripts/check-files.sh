#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Repository hygiene gates:
#   - no tracked text file longer than MAX_LINES (default 300), except
#     generated license texts (THIRD_PARTY_NOTICES.md, tools/gennotices)
#   - every Go file carries the Akyros Labs copyright + SPDX header
set -eu

MAX_LINES="${MAX_LINES:-300}"
status=0

for f in $(git ls-files -co --exclude-standard -- '*.go' '*.md' '*.yml' '*.yaml' '*.sh' '*.css' '*.js' '*.html'); do
  case "$f" in LICENSE | THIRD_PARTY_NOTICES.md | */THIRD_PARTY_NOTICES.md) continue ;; esac
  lines=$(wc -l < "$f" | tr -d ' ')
  if [ "$lines" -gt "$MAX_LINES" ]; then
    echo "too long: $f ($lines lines, max $MAX_LINES)"
    status=1
  fi
done

for f in $(git ls-files -co --exclude-standard -- '*.go'); do
  if ! head -n 3 "$f" | grep -q 'Copyright © .* Akyros Labs LLC'; then
    echo "missing copyright header: $f"
    status=1
  fi
  if ! head -n 3 "$f" | grep -q 'SPDX-License-Identifier: BUSL-1.1'; then
    echo "missing SPDX header: $f"
    status=1
  fi
done

[ "$status" -eq 0 ] && echo "file checks passed"
exit "$status"
