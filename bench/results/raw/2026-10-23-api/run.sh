#!/bin/sh
# API Gateway overhead: the mock provider called directly and through
# /api/plain and /api/guarded (JSON bodies inspected both ways).
cd "$(dirname "$0")"
BODY='{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}'
./mockllm -addr 127.0.0.1:19393 -chunks 20 > /dev/null 2>&1 &
./promptgate start --ui off --config bench.yaml > gw.log 2>&1 &
sleep 1.5
KEY=$(cat key)
run() { ./loadgen -url "$1" ${2:+-H "Authorization: Bearer $2"} -H "Content-Type: application/json" -body "$BODY" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct:  $(run http://127.0.0.1:19393/v1/chat/completions "" $c)"
  echo "r$round c=$c plain:   $(run http://127.0.0.1:27808/api/plain/chat/completions "$KEY" $c)"
  echo "r$round c=$c guarded: $(run http://127.0.0.1:27808/api/guarded/chat/completions "$KEY" $c)"
done; done
echo "== rows $(sqlite3 /tmp/pgbench-api.db "select surface, count(*) from requests group by surface" 2>/dev/null | tr '\n' ' ')"
pkill -f "promptgate start --ui off --config bench.yaml"; pkill -f "mockllm -addr 127.0.0.1:19393"
