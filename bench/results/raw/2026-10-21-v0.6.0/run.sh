#!/bin/sh
cd "$(dirname "$0")"
BODY='{"model":"fast","messages":[{"role":"user","content":"hi"}]}'
echo "== start, heap, rss"
for round in 1 2 3 4 5; do for v in 05 06; do
  port=278$v; t0=$(python3 -c 'import time;print(time.time())')
  ./pg$v start --config cfg$v/pg.yaml > gw$v.log 2>&1 & pid=$!
  until curl -fs http://127.0.0.1:$port/healthz >/dev/null 2>&1; do sleep 0.005; done
  t1=$(python3 -c 'import time;print(time.time())'); sleep 1
  heap=$(curl -s http://127.0.0.1:298$v/metrics | grep '^go_memstats_heap_alloc_bytes' | awk '{printf "%.1f", $2/1048576}')
  rss=$(ps -o rss= -p $pid | awk '{printf "%.0f", $1/1024}')
  echo "v$v ready=$(python3 -c "print(round(($t1-$t0)*1000))")ms heap=${heap}MB rss=${rss}MB"
  kill $pid; wait $pid 2>/dev/null
done; done
./pg05 start --config cfg05/pg.yaml > gw05.log 2>&1 &
./pg06 start --config cfg06/pg.yaml > gw06.log 2>&1 &
sleep 1.5
run() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "X-PromptGate-User: alice" -H "Content-Type: application/json" -body "$BODY" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== proxy"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct: $(./loadgen -url http://127.0.0.1:19393/v1/chat/completions -H 'Content-Type: application/json' -body '{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}' -c $c -d 15s | head -2 | tr '\n' ' ')"
  echo "r$round c=$c v05: $(run http://127.0.0.1:27805/v1/chat/completions "$(cat k05)" $c)"
  echo "r$round c=$c v06: $(run http://127.0.0.1:27806/v1/chat/completions "$(cat k06)" $c)"
done; done
echo "== endpoints c=1 v06"
echo "ticket: $(./loadgen -url http://127.0.0.1:27806/gw/ticket -H "Authorization: Bearer $(cat k06)" -H 'X-PromptGate-User: alice' -H 'Content-Type: application/json' -body '{"variables":{"priority":"high","body":"Printer on fire"}}' -c 1 -d 10s | head -2 | tr '\n' ' ')"
echo "== sign in"
PW=$(cat cfg06/ui-initial-password); J=jar.txt; rm -f $J; B=http://127.0.0.1:27879
curl -s -c $J -o /dev/null -d "name=admin&password=$PW" $B/login
TOK=$(curl -s -b $J $B/account/password | grep -o 'csrf-token" content="[^"]*' | cut -d'"' -f3)
curl -s -b $J -c $J -o /dev/null --data-urlencode "csrf=$TOK" --data-urlencode "current=$PW" --data-urlencode "new=bench password 1" --data-urlencode "confirm=bench password 1" $B/account/password
C=$(grep pg_session $J | awk '{print $6"="$7}')
echo "== busy UI"
LAST=$(curl -s -b $J $B/logs | grep -o 'data-id="[0-9]*"' | head -1 | grep -o '[0-9]*')
curl -s -N -b $J "$B/logs/stream?after=$LAST" > stream.out &
spid=$!
( while true; do curl -s -o /dev/null -b $J $B/; curl -s -o /dev/null -b $J $B/logs; sleep 1; done ) > /dev/null 2>&1 &
l1=$!
( while true; do curl -s -o /dev/null -b $J $B/cost; sleep 2; done ) > /dev/null 2>&1 &
l2=$!
sleep 1
for r in 1 2; do echo "busy r$r c=16 v06: $(run http://127.0.0.1:27806/v1/chat/completions "$(cat k06)" 16)"; done
kill $spid $l1 $l2
echo "stream bytes $(wc -c < stream.out), skips $(grep -c 'event: skip' stream.out)"
echo "== UI pages"
for p in / /logs "/logs?status=5xx&since=all" /cost "/cost?range=90d&by=key" /endpoints /endpoints/ticket /keys /settings/pricing "/policies/effective?key=bench&endpoint=ticket"; do
  echo "$p: $(./loadgen -method GET -url "$B$p" -H "Cookie: $C" -c 1 -d 5s -warmup 3 | head -2 | tr '\n' ' ')"
done
echo "== rows $(sqlite3 cfg06/pg.db 'select count(*) from requests' 2>/dev/null)"
pkill -f "pg0[56] start"
