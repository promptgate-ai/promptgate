#!/bin/sh
# v0.8.0 release run: start and RSS, the proxy A/B against v0.7.0, the
# MCP tool call on both, and the API Gateway on v0.8.0.
cd "$(dirname "$0")"
BODY='{"model":"fast","messages":[{"role":"user","content":"hi"}]}'
META='"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}'
CALL='{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"s0__tool3","arguments":{"q":"what is new"},'$META'}}'
API='{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}'
./mockllm -addr 127.0.0.1:19393 -chunks 20 > /dev/null 2>&1 &
./mockmcp -addr 127.0.0.1:19494 -tools 20 > /dev/null 2>&1 &
sleep 0.5
echo "== start, rss"
for round in 1 2 3; do for v in 07 08; do
  t0=$(python3 -c 'import time;print(time.time())')
  ./pg$v start --ui off --config cfg$v/pg.yaml > gw$v.log 2>&1 & pid=$!
  until curl -fs http://127.0.0.1:278$v/healthz >/dev/null 2>&1; do sleep 0.005; done
  t1=$(python3 -c 'import time;print(time.time())'); sleep 1
  rss=$(ps -o rss= -p $pid | awk '{printf "%.0f", $1/1024}')
  echo "v$v ready=$(python3 -c "print(round(($t1-$t0)*1000))")ms rss=${rss}MB"
  kill $pid; wait $pid 2>/dev/null
done; done
./pg07 start --ui off --config cfg07/pg.yaml > gw07.log 2>&1 &
./pg08 start --ui off --config cfg08/pg.yaml > gw08.log 2>&1 &
sleep 1.5
run() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "X-PromptGate-User: alice" -H "Content-Type: application/json" -body "$BODY" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== proxy"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct: $(./loadgen -url http://127.0.0.1:19393/v1/chat/completions -H 'Content-Type: application/json' -body "$API" -c $c -d 15s | head -2 | tr '\n' ' ')"
  echo "r$round c=$c v07: $(run http://127.0.0.1:27807/v1/chat/completions "$(cat k07)" $c)"
  echo "r$round c=$c v08: $(run http://127.0.0.1:27808/v1/chat/completions "$(cat k08)" $c)"
done; done
mcp() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "Content-Type: application/json" -H "MCP-Protocol-Version: 2026-07-28" -H "Mcp-Method: tools/call" -H "Mcp-Name: s0__tool3" -body "$CALL" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== mcp tool call"
for c in 1 16; do
  echo "c=$c v07: $(mcp http://127.0.0.1:27807/mcp "$(cat k07)" $c)"
  echo "c=$c v08: $(mcp http://127.0.0.1:27808/mcp "$(cat k08)" $c)"
done
echo "== api gateway (v0.8.0, guardrails on both bodies)"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct: $(./loadgen -url http://127.0.0.1:19393/v1/chat/completions -H 'Content-Type: application/json' -body "$API" -c $c -d 15s | head -2 | tr '\n' ' ')"
  echo "r$round c=$c api: $(./loadgen -url http://127.0.0.1:27808/api/llm/chat/completions -H "Authorization: Bearer $(cat k08)" -H 'Content-Type: application/json' -body "$API" -c $c -d 15s | head -2 | tr '\n' ' ')"
done; done
echo "== rows v08 $(sqlite3 cfg08/pg.db "select surface, count(*) from requests group by surface" 2>/dev/null | tr '\n' ' ')"
pkill -f "pg0[78] start"; pkill -f "mockllm -addr 127.0.0.1:19393"; pkill -f "mockmcp -addr 127.0.0.1:19494"
