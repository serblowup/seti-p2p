#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

RESULTS_DIR=${RESULTS_DIR:-results/4}
PORT_A=${PORT_A:-9201}
PORT_B=${PORT_B:-9202}

mkdir -p "$RESULTS_DIR"
rm -f "$RESULTS_DIR/secure.pcap" "$RESULTS_DIR/tcpdump.err" \
      "$RESULTS_DIR/payload.hex" "$RESULTS_DIR/payload.bin" "$RESULTS_DIR/payload.txt"
go build -o bin/node ./cmd/node

STATE=$(mktemp -d)
PID_A=""
PID_B=""
TCPDUMP_PID=""
cleanup() {
  [ -n "$PID_A" ] && kill "$PID_A" 2>/dev/null || true
  [ -n "$PID_B" ] && kill "$PID_B" 2>/dev/null || true
  [ -n "$TCPDUMP_PID" ] && kill "$TCPDUMP_PID" 2>/dev/null || true
  rm -rf "$STATE"
}
trap cleanup EXIT

mkdir -p "$STATE/a" "$STATE/b"
cat > "$STATE/a.json" <<EOF
{"state_dir":"$STATE/a","listen_host":"127.0.0.1","listen_port":$PORT_A,"bootstrap_peers":[],"node_id_bits":256,"k_bucket_size":3,"alpha":3,"connect_timeout_ms":3000,"read_timeout_ms":5000,"ping_timeout_ms":5000,"max_frame_payload":65536,"protocol_version":1,"log_level":"INFO","ttl_seconds":180}
EOF
cat > "$STATE/b.json" <<EOF
{"state_dir":"$STATE/b","listen_host":"127.0.0.1","listen_port":$PORT_B,"bootstrap_peers":[{"host":"127.0.0.1","port":$PORT_A}],"node_id_bits":256,"k_bucket_size":3,"alpha":3,"connect_timeout_ms":3000,"read_timeout_ms":5000,"ping_timeout_ms":5000,"max_frame_payload":65536,"protocol_version":1,"log_level":"INFO","ttl_seconds":180}
EOF

./bin/node -config "$STATE/a.json" > "$STATE/a.log" 2>&1 &
PID_A=$!
sleep 0.5

if command -v tcpdump >/dev/null 2>&1; then
  tcpdump -i lo -w "$RESULTS_DIR/secure.pcap" "tcp port $PORT_A or tcp port $PORT_B" 2>"$RESULTS_DIR/tcpdump.err" &
  TCPDUMP_PID=$!
  sleep 0.5
else
  echo "tcpdump not found; skipping pcap capture"
fi

./bin/node -config "$STATE/b.json" > "$STATE/b.log" 2>&1 &
PID_B=$!
sleep 2.5

if [ -n "$TCPDUMP_PID" ]; then
  kill -TERM "$TCPDUMP_PID" 2>/dev/null || true
  wait "$TCPDUMP_PID" 2>/dev/null || true
  TCPDUMP_PID=""
fi

if [ -s "$RESULTS_DIR/tcpdump.err" ]; then
  echo "tcpdump stderr:"
  cat "$RESULTS_DIR/tcpdump.err"
fi

fail=0
if [ -f "$RESULTS_DIR/secure.pcap" ]; then
  pkts=$(tcpdump -r "$RESULTS_DIR/secure.pcap" 2>/dev/null | wc -l)
  echo "pcap packets: $pkts"
  if [ "$pkts" -eq 0 ]; then
    echo "FAIL: pcap is empty"
    fail=1
  fi

  SCAN=""
  if command -v tshark >/dev/null 2>&1; then
    tshark -r "$RESULTS_DIR/secure.pcap" -T fields -e data.data 2>/dev/null \
      | tr -d ':\n' > "$RESULTS_DIR/payload.hex" || true
    if [ -s "$RESULTS_DIR/payload.hex" ]; then
      if command -v xxd >/dev/null 2>&1; then
        xxd -r -p "$RESULTS_DIR/payload.hex" > "$RESULTS_DIR/payload.bin" 2>/dev/null || true
      elif command -v python3 >/dev/null 2>&1; then
        python3 -c 'import sys,binascii;open(sys.argv[1],"wb").write(binascii.unhexlify(sys.stdin.read().strip()))' \
          "$RESULTS_DIR/payload.bin" < "$RESULTS_DIR/payload.hex" 2>/dev/null || true
      fi
      [ -s "$RESULTS_DIR/payload.bin" ] && SCAN="$RESULTS_DIR/payload.bin"
    fi
  fi
  if [ -z "$SCAN" ]; then
    tcpdump -r "$RESULTS_DIR/secure.pcap" -A 2>/dev/null > "$RESULTS_DIR/payload.txt" || true
    SCAN="$RESULTS_DIR/payload.txt"
  fi

  for pat in '"sender":' '"target_node_id":' '"record":' '"contacts":' '"stored":'; do
    if [ -f "$SCAN" ] && grep -a -q "$pat" "$SCAN"; then
      echo "FAIL: plaintext application payload '$pat' found in pcap"
      fail=1
    fi
  done
  if [ "$fail" -eq 0 ]; then
    echo "PASS: no plaintext application payload in pcap"
  fi
fi

for pat in '"sender":' '"target_node_id":' '"record":' '"contacts":'; do
  if grep -a -q "$pat" "$STATE"/*.log; then
    echo "FAIL: plaintext application payload '$pat' found in logs"
    fail=1
  fi
done
if [ "$fail" -eq 0 ]; then
  echo "PASS: no plaintext application payload in logs"
fi
exit "$fail"