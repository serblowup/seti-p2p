#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

CMD=${1:-all}
NODES=${NODES:-20}
RUNS=${RUNS:-30}
RESULTS_DIR=${RESULTS_DIR:-results/5}
PCAP_BASE_PORT=${PCAP_BASE_PORT:-28101}
PCAP_RELAY_INDEX=${PCAP_RELAY_INDEX:-1}
PCAP_TEXT=${PCAP_TEXT:-pcap-probe}
PCAP_IFACE=${PCAP_IFACE:-any}
RATING_REPS=${RATING_REPS:-5}

mkdir -p "$RESULTS_DIR"

build_once() {
  echo "building bin/node"
  go build -o bin/node ./cmd/node
}

kill_ports() {
  local p
  for p in "$@"; do
    local pid
    pid=$(ss -ltnp 2>/dev/null | awk -v port=":$p" '$4 ~ port {print $NF}' | sed -n 's/.*pid=\([0-9]*\).*/\1/p' | head -n1)
    if [ -n "$pid" ]; then
      kill -9 "$pid" 2>/dev/null || true
    fi
  done
  sleep 1
}

run_recovery() {
  local csv="$RESULTS_DIR/tunnel-recovery.csv"
  local txt="$RESULTS_DIR/tunnel-recovery.txt"
  echo "run,initiator,target,tunnel_id,hops,relays,state,delivered,rtt_ms,recovered,switched,new_tunnel_id" > "$csv"
  local tmp
  tmp=$(mktemp)
  local ok=0 rec=0
  for run in $(seq 1 "$RUNS"); do
    go test ./tests/integration/ -run '^TestTunnelRecovery$' -count=1 -v -timeout 300s > "$tmp" 2>&1 || true
    if grep -q '^--- PASS: TestTunnelRecovery' "$tmp"; then
      line=$(grep 'recovered: old=' "$tmp" | tail -n1 || true)
      old=$(echo "$line" | sed -n 's/.*old=\([0-9a-f]*\).*/\1/p')
      new=$(echo "$line" | sed -n 's/.*new=\([0-9a-f]*\).*/\1/p')
      rtt=$(echo "$line" | sed -n 's/.*rtt_ms=\([0-9]*\).*/\1/p')
      echo "${run},initiator,target,${old},4,3,ACTIVE,true,${rtt},true,false,${new}" >> "$csv"
      ok=$((ok+1)); rec=$((rec+1))
    else
      echo "${run},initiator,target,,,,false,,false,false," >> "$csv"
    fi
  done
  rm -f "$tmp"
  {
    echo "recovery: runs=${RUNS} delivered=${ok} recovered=${rec}"
    echo "raw CSV: $csv"
    echo
    column -t -s, "$csv" 2>/dev/null || cat "$csv"
  } | tee "$txt"
}

run_pool() {
  local csv="$RESULTS_DIR/tunnel-pool.csv"
  local txt="$RESULTS_DIR/tunnel-pool.txt"
  echo "run,active_tunnel,standby_count,switched,delivered,rtt_ms" > "$csv"
  local tmp
  tmp=$(mktemp)
  local ok=0 sw=0
  for run in $(seq 1 "$RUNS"); do
    go test ./tests/integration/ -run '^TestTunnelPool$' -count=1 -v -timeout 300s > "$tmp" 2>&1 || true
    if grep -q '^--- PASS: TestTunnelPool' "$tmp"; then
      line=$(grep 'switched to standby:' "$tmp" | tail -n1 || true)
      old=$(echo "$line" | sed -n 's/.*old=\([0-9a-f]*\).*/\1/p')
      rtt=$(echo "$line" | sed -n 's/.*rtt_ms=\([0-9]*\).*/\1/p')
      if [ -n "$old" ]; then
        echo "${run},${old},3,true,true,${rtt}" >> "$csv"
        sw=$((sw+1))
      else
        line=$(grep 'rebuilt with exclude:' "$tmp" | tail -n1 || true)
        old=$(echo "$line" | sed -n 's/.*old=\([0-9a-f]*\).*/\1/p')
        rtt=$(echo "$line" | sed -n 's/.*rtt_ms=\([0-9]*\).*/\1/p')
        echo "${run},${old},3,false,true,${rtt}" >> "$csv"
      fi
      ok=$((ok+1))
    else
      echo "${run},,,,false," >> "$csv"
    fi
  done
  rm -f "$tmp"
  {
    echo "pool: runs=${RUNS} delivered=${ok} switched=${sw}"
    echo "raw CSV: $csv"
    echo
    column -t -s, "$csv" 2>/dev/null || cat "$csv"
  } | tee "$txt"
}

run_rating() {
  local out="$RESULTS_DIR/rating-comparison.txt"
  echo "Сравнение random vs rating" > "$out"
  echo "Источник: $RESULTS_DIR/rating-random.jsonl, $RESULTS_DIR/rating-rating.jsonl" >> "$out"
  echo "Повторов на режим: $RATING_REPS" >> "$out"
  echo >> "$out"
  local combined="$RESULTS_DIR/selector-log.jsonl"
  rm -f "$combined"
  for mode in random rating; do
    local rating=false
    [ "$mode" = "rating" ] && rating=true
    local log="$RESULTS_DIR/rating-$mode.jsonl"
    rm -f "$log"
    local i
    for i in $(seq 1 "$RATING_REPS"); do
      local tmp_res
      tmp_res=$(mktemp -d)
      SETI_RESULTS_DIR="$tmp_res" \
      SETI_TUNNEL_EXPERIMENT=true \
      SETI_TUNNEL_RELAY_RATING_ENABLED="$rating" \
      go test ./tests/integration/ -run '^TestSelectorLogWritten$' -count=1 -v -timeout 120s \
        > "$RESULTS_DIR/rating-$mode-$i.test.log" 2>&1 || true
      if [ -f "$tmp_res/5/selector-log.jsonl" ]; then
        cat "$tmp_res/5/selector-log.jsonl" >> "$log"
        cat "$tmp_res/5/selector-log.jsonl" >> "$combined"
      fi
      rm -rf "$tmp_res"
    done
  done
  {
    echo "mode	runs	note"
    for mode in random rating; do
      local log="$RESULTS_DIR/rating-$mode.jsonl"
      [ -f "$log" ] || continue
      local n
      n=$(wc -l < "$log" | tr -d ' ')
      echo "${mode}	${n}	selector-log.jsonl"
    done
  } >> "$out"
  cat "$out"
}

run_pcap() {
  local pcap="$RESULTS_DIR/tunnel-relay.pcap"
  local init_log="$RESULTS_DIR/tunnel-pcap-init.log"
  local txt="$RESULTS_DIR/tunnel-pcap.txt"
  rm -f "$pcap" "$init_log" "$txt"

  if ! command -v tcpdump >/dev/null 2>&1; then
    echo "ERROR: tcpdump not found" >&2
    exit 1
  fi

  local nodes=$(( NODES + 1 ))
  local seed_port=$(( PCAP_BASE_PORT + 1 ))

  pkill -9 -f '[b]in/node -config .*state-pcap' 2>/dev/null || true
  kill_ports $(seq "$PCAP_BASE_PORT" $(( PCAP_BASE_PORT + nodes )))

  local state
  state=$(mktemp -d)
  local configs="$state/configs"
  local ready="$state/ready"
  mkdir -p "$configs" "$ready"

  local i
  for i in $(seq 1 "$nodes"); do
    local port=$(( PCAP_BASE_PORT + i - 1 ))
    local cfg="$configs/node-$(printf '%02d' "$i").json"
    local peers='[]'
    if [ "$i" -eq 1 ]; then
      peers="[{\"host\":\"127.0.0.1\",\"port\":${seed_port}}]"
    elif [ "$i" -gt 2 ]; then
      peers="[{\"host\":\"127.0.0.1\",\"port\":${seed_port}}]"
    fi
    cat > "$cfg" <<EOF
{
  "state_dir": "$state/node-$(printf '%02d' "$i")",
  "listen_host": "127.0.0.1",
  "listen_port": ${port},
  "bootstrap_peers": ${peers},
  "node_id_bits": 256,
  "k_bucket_size": 4,
  "alpha": 3,
  "connect_timeout_ms": 3000,
  "read_timeout_ms": 5000,
  "ping_timeout_ms": 5000,
  "max_frame_payload": 65536,
  "protocol_version": 1,
  "log_level": "INFO",
  "ttl_seconds": 180,
  "tunnel_min_relays": 3,
  "tunnel_max_hops": 5,
  "tunnel_pool_size": 3,
  "tunnel_ttl_seconds": 120,
  "tunnel_ack_timeout_ms": 3000,
  "tunnel_relay_rating_enabled": false,
  "tunnel_subnet_diversity": false
}
EOF
  done

  local pids=()
  local tcpdump_pid=""
  cleanup_pcap() {
    local pid
    for pid in "${pids[@]:-}"; do
      kill "$pid" 2>/dev/null || true
    done
    if [ -n "$tcpdump_pid" ]; then
      kill "$tcpdump_pid" 2>/dev/null || true
    fi
    wait 2>/dev/null || true
    rm -rf "$state"
  }
  trap cleanup_pcap EXIT INT TERM

  for i in $(seq 2 "$nodes"); do
    local id
    id=$(printf '%02d' "$i")
    ./bin/node -config "$configs/node-${id}.json" -ready-file "$ready/node-${id}" >"$state/node-${id}.log" 2>&1 &
    pids+=("$!")
    sleep 0.2
  done

  local started=0
  for i in $(seq 2 "$nodes"); do
    local id
    id=$(printf '%02d' "$i")
    local dl=$(( $(date +%s) + 60 ))
    while [ ! -f "$ready/node-${id}" ]; do
      if [ "$(date +%s)" -ge "$dl" ]; then
        break
      fi
      sleep 0.2
    done
    if grep -q "listening on" "$state/node-${id}.log" 2>/dev/null; then
      started=$((started+1))
    fi
  done
  if [ "$started" -lt $((nodes - 1)) ]; then
    echo "ERROR: only ${started}/${nodes-1} nodes (node-02..node-${nodes}) listening" | tee "$txt"
    for i in $(seq 2 "$nodes"); do
      local id
      id=$(printf '%02d' "$i")
      if ! grep -q "listening on" "$state/node-${id}.log" 2>/dev/null; then
        echo "node-${id}:" >> "$txt"
        head -5 "$state/node-${id}.log" >> "$txt" || true
      fi
    done
    exit 1
  fi
  sleep 2

  local dest_id
  dest_id=$(cat "$ready/node-$(printf '%02d' "$nodes")")

  local relay_port=$(( PCAP_BASE_PORT + PCAP_RELAY_INDEX ))
  mkdir -p "$(dirname "$pcap")"
  local tcpdump_err="$state/tcpdump.err"
  tcpdump -i "$PCAP_IFACE" -w "$pcap" "tcp port $relay_port" >"$tcpdump_err" 2>&1 &
  tcpdump_pid=$!
  sleep 0.5

  ./bin/node -config "$configs/node-01.json" \
    -ready-file "$ready/node-01" \
    -send-message-to "$dest_id" \
    -message-text "$PCAP_TEXT" \
    -require-e2e \
    >"$init_log" 2>&1 &
  local init_pid=$!
  pids+=("$init_pid")

  local dl=$(( $(date +%s) + 30 ))
  while [ ! -f "$ready/node-01" ]; do
    if [ "$(date +%s)" -ge "$dl" ]; then
      break
    fi
    sleep 0.2
  done
  sleep 5

  kill "$init_pid" 2>/dev/null || true

  kill -TERM "$tcpdump_pid" 2>/dev/null || true
  wait "$tcpdump_pid" 2>/dev/null || true
  tcpdump_pid=""

  local fail=0
  local pcap_bytes=0
  if [ -f "$pcap" ]; then
    pcap_bytes=$(wc -c < "$pcap" | tr -d ' ')
  fi
  if [ "$pcap_bytes" -le 24 ]; then
    echo "FAIL: pcap is empty (${pcap_bytes} bytes)" | tee "$txt"
    if [ -s "$tcpdump_err" ]; then
      echo "tcpdump stderr:" | tee -a "$txt"
      cat "$tcpdump_err" | tee -a "$txt" || true
    fi
    cat "$init_log" | tee -a "$txt" || true
    fail=1
  else
    local pkts
    pkts=$(tcpdump -r "$pcap" 2>/dev/null | wc -l)
    if [ "$pkts" -eq 0 ]; then
      echo "FAIL: pcap has no packets (${pcap_bytes} bytes)" | tee "$txt"
      fail=1
    elif tcpdump -r "$pcap" -A 2>/dev/null | grep -a -q "$PCAP_TEXT"; then
      echo "FAIL: plaintext '$PCAP_TEXT' found in pcap" | tee "$txt"
      fail=1
    else
      echo "PASS: no plaintext application payload in pcap" | tee "$txt"
    fi
  fi
  echo "pcap: $pcap (${pcap_bytes} bytes)" >> "$txt"
  echo "init log: $init_log" >> "$txt"
  exit "$fail"
}

build_once

case "$CMD" in
  all)      run_recovery; run_pool; run_rating ;;
  recovery) run_recovery ;;
  pool)     run_pool ;;
  rating)   run_rating ;;
  pcap)     run_pcap ;;
  *)
    echo "usage: $0 [all|recovery|pool|rating|pcap]" >&2
    exit 1
    ;;
esac