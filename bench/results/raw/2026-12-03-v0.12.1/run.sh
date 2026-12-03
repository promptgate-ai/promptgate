#!/bin/sh
# v0.12.1 release run: start and RSS (v0.12.1 migrates the log to schema
# v20 at its first start), the proxy A/B against v0.12.0, MCP tool calls
# and the merged tools/list of ten servers.
cd "$(dirname "$0")" || exit 1
BODY='{"model":"fast","messages":[{"role":"user","content":"hi"}]}'
TOOL=$(cat tool.json)
META='"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}'
CALL='{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"s0__tool3","arguments":{"q":"what is new"},'$META'}}'
LIST='{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{'$META'}}'
./mockllm -addr 127.0.0.1:19393 -chunks 20 > /dev/null 2>&1 & m1=$!
./mockmcp -addr 127.0.0.1:19494 -tools 20 > /dev/null 2>&1 & m2=$!
sleep 0.5
bin() { case $1 in 12) echo ./pg12;; *) echo ./pg121;; esac; }
port() { grep -o 'listen: 127.0.0.1:278[0-9]*' "cfg$1/pg.yaml" | cut -d: -f3; }
gw() { HOME="$PWD/h$1" "$(bin "$1")" start --ui off --config "cfg$1/pg.yaml" > "gw$1.log" 2>&1; }
echo "== start, rss"
for round in 1 2 3; do for v in 12 121; do
  t0=$(python3 -c 'import time;print(time.time())')
  gw "$v" &
  until curl -fs "http://127.0.0.1:$(port "$v")/healthz" >/dev/null 2>&1; do sleep 0.005; done
  t1=$(python3 -c 'import time;print(time.time())'); sleep 1
  pid=$(pgrep -f "config cfg$v/pg.yaml\$" | head -1)
  rss=$(ps -o rss= -p "$pid" | awk '{printf "%.0f", $1/1024}')
  echo "v$v ready=$(python3 -c "print(round(($t1-$t0)*1000))")ms rss=${rss}MB"
  kill "$pid"; while kill -0 "$pid" 2>/dev/null; do sleep 0.05; done
done; done
for v in 12 121; do gw $v & done
sleep 1.5
run() { ./loadgen -url "http://127.0.0.1:$(port "$1")/v1/chat/completions" -H "Authorization: Bearer $(cat "k$1")" -H "X-PromptGate-User: alice" -H "Content-Type: application/json" -body "$2" -c "$3" -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== proxy"
for round in 1 2; do for c in 1 16; do
  for v in 12 121; do echo "r$round c=$c v$v plain: $(run $v "$BODY" $c)"; done
  for v in 12 121; do echo "r$round c=$c v$v tool:  $(run $v "$TOOL" $c)"; done
done; done
mcpcall() { ./loadgen -url "http://127.0.0.1:$(port "$1")/mcp" -H "Authorization: Bearer $(cat "k$1")" -H "Content-Type: application/json" -H "MCP-Protocol-Version: 2026-07-28" -H "Mcp-Method: tools/call" -H "Mcp-Name: s0__tool3" -body "$CALL" -c "$2" -d 15s | head -2 | tr '\n' ' '; echo; }
mcplist() { ./loadgen -url "http://127.0.0.1:$(port "$1")/mcp" -H "Authorization: Bearer $(cat "k$1")" -H "Content-Type: application/json" -H "MCP-Protocol-Version: 2026-07-28" -H "Mcp-Method: tools/list" -body "$LIST" -c "$2" -d 15s | head -2 | tr '\n' ' '; echo; }
echo "== mcp"
for round in 1 2; do for c in 1 16; do for v in 12 121; do
  echo "r$round c=$c v$v call: $(mcpcall $v $c)"
  echo "r$round c=$c v$v list: $(mcplist $v $c)"
done; done; done
echo "== load average: $(uptime | sed 's/.*load averages*: //')"
pkill -f "config cfg(12|121)/"; kill "$m1" "$m2"
