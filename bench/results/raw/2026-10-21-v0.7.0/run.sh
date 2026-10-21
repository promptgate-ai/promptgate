#!/bin/sh
# v0.7.0 release run: the proxy A/B against v0.6.0, and the MCP gateway.
cd "$(dirname "$0")"
BODY='{"model":"fast","messages":[{"role":"user","content":"hi"}]}'
META='"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}'
CALL='{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"s0__tool3","arguments":{"q":"what is new"},'$META'}}'
DIRECT='{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"tool3","arguments":{"q":"what is new"},'$META'}}'
LIST='{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{'$META'}}'
./mockllm -addr 127.0.0.1:19393 -chunks 20 > /dev/null 2>&1 &
./mockmcp -addr 127.0.0.1:19494 -tools 20 > /dev/null 2>&1 &
sleep 0.5
echo "== start, rss"
for round in 1 2 3; do for v in 06 07; do
  t0=$(python3 -c 'import time;print(time.time())')
  ./pg$v start --ui off --config cfg$v/pg.yaml > gw$v.log 2>&1 & pid=$!
  until curl -fs http://127.0.0.1:278$v/healthz >/dev/null 2>&1; do sleep 0.005; done
  t1=$(python3 -c 'import time;print(time.time())'); sleep 1
  rss=$(ps -o rss= -p $pid | awk '{printf "%.0f", $1/1024}')
  echo "v$v ready=$(python3 -c "print(round(($t1-$t0)*1000))")ms rss=${rss}MB"
  kill $pid; wait $pid 2>/dev/null
done; done
./pg06 start --ui off --config cfg06/pg.yaml > gw06.log 2>&1 &
./pg07 start --ui off --config cfg07/pg.yaml > gw07.log 2>&1 &
sleep 1.5
run() { ./loadgen -url "$1" -H "Authorization: Bearer $2" -H "X-PromptGate-User: alice" -H "Content-Type: application/json" -body "$BODY" -c $3 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== proxy"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct: $(./loadgen -url http://127.0.0.1:19393/v1/chat/completions -H 'Content-Type: application/json' -body '{"model":"mock-1","messages":[{"role":"user","content":"hi"}]}' -c $c -d 15s | head -2 | tr '\n' ' ')"
  echo "r$round c=$c v06: $(run http://127.0.0.1:27806/v1/chat/completions "$(cat k06)" $c)"
  echo "r$round c=$c v07: $(run http://127.0.0.1:27807/v1/chat/completions "$(cat k07)" $c)"
done; done
mcp() { ./loadgen -url "$1" -H "Authorization: Bearer $(cat k07)" -H "Content-Type: application/json" -H "MCP-Protocol-Version: 2026-07-28" -H "Mcp-Method: $2" ${3:+-H "Mcp-Name: $3"} -body "$4" -c $5 -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== mcp"
for round in 1 2; do for c in 1 16; do
  echo "r$round c=$c direct call: $(mcp http://127.0.0.1:19494/s0 tools/call tool3 "$DIRECT" $c)"
  echo "r$round c=$c gateway call: $(mcp http://127.0.0.1:27807/mcp tools/call s0__tool3 "$CALL" $c)"
  echo "r$round c=$c gateway list (10 servers, 200 tools, cached): $(mcp http://127.0.0.1:27807/mcp tools/list "" "$LIST" $c)"
done; done
echo "== rows $(sqlite3 cfg07/pg.db "select surface, count(*) from requests group by surface" 2>/dev/null | tr '\n' ' ')"
pkill -f "pg0[67] start"; pkill -f mockllm; pkill -f mockmcp
