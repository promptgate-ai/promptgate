#!/bin/sh
# v0.9.0 release run: start and RSS, the proxy A/B against v0.8.1 (same
# config), v0.9.0 with a 10,000-entry keyword list, MCP tool calls.
cd "$(dirname "$0")"
BODY='{"model":"fast","messages":[{"role":"user","content":"hi"}]}'
META='"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}'
CALL='{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"s0__tool3","arguments":{"q":"what is new"},'$META'}}'
API='{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}'
./mockllm -addr 127.0.0.1:19393 -chunks 20 > /dev/null 2>&1 & m1=$!
./mockmcp -addr 127.0.0.1:19494 -tools 20 > /dev/null 2>&1 & m2=$!
sleep 0.5
bin() { if [ "$1" = 081 ]; then echo ./pg081; else echo ./pg09; fi; }
echo "== start, rss"
for round in 1 2 3; do for v in 081 09 09l; do
  port=$(grep -o 'listen: 127.0.0.1:278[0-9]*' cfg$v/pg.yaml | cut -d: -f3)
  t0=$(python3 -c 'import time;print(time.time())')
  $(bin $v) start --ui off --config cfg$v/pg.yaml > gw$v.log 2>&1 & pid=$!
  until curl -fs http://127.0.0.1:$port/healthz >/dev/null 2>&1; do sleep 0.005; done
  t1=$(python3 -c 'import time;print(time.time())'); sleep 1
  rss=$(ps -o rss= -p $pid | awk '{printf "%.0f", $1/1024}')
  echo "v$v ready=$(python3 -c "print(round(($t1-$t0)*1000))")ms rss=${rss}MB"
  kill $pid; wait $pid 2>/dev/null
done; done
./pg081 start --ui off --config cfg081/pg.yaml > gw081.log 2>&1 & g1=$!
./pg09 start --ui off --config cfg09/pg.yaml > gw09.log 2>&1 & g2=$!
./pg09 start --ui off --config cfg09l/pg.yaml > gw09l.log 2>&1 & g3=$!
sleep 1.5
run() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "X-PromptGate-User: alice" -H "Content-Type: application/json" -body "$BODY" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== proxy"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct: $(./loadgen -url http://127.0.0.1:19393/v1/chat/completions -H 'Content-Type: application/json' -body "$API" -c $c -d 15s | head -2 | tr '\n' ' ')"
  echo "r$round c=$c v081: $(run http://127.0.0.1:27808/v1/chat/completions "$(cat k081)" $c)"
  echo "r$round c=$c v09: $(run http://127.0.0.1:27809/v1/chat/completions "$(cat k09)" $c)"
  echo "r$round c=$c v09+list10k: $(run http://127.0.0.1:27810/v1/chat/completions "$(cat k09l)" $c)"
done; done
mcp() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "Content-Type: application/json" -H "MCP-Protocol-Version: 2026-07-28" -H "Mcp-Method: tools/call" -H "Mcp-Name: s0__tool3" -body "$CALL" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== mcp tool call"
for c in 1 16; do
  echo "c=$c v081: $(mcp http://127.0.0.1:27808/mcp "$(cat k081)" $c)"
  echo "c=$c v09: $(mcp http://127.0.0.1:27809/mcp "$(cat k09)" $c)"
done
echo "== load average: $(uptime | sed 's/.*load averages*: //')"
kill $g1 $g2 $g3 $m1 $m2; wait 2>/dev/null
