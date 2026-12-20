#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

COMPOSE_FILE="docker-compose.underlay.yml"
OUT_DIR="${OUT_DIR:-results/7/underlay}"
mkdir -p "$OUT_DIR"

cleanup() {
  docker compose -f "$COMPOSE_FILE" down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

cat > "$OUT_DIR/underlay-topology.txt" <<'EOF'
Restricted Underlay Topology (E7-5)
===================================
[net_a (internal)] : node-a1 (9211), node-a2 (9212), node-a3 (9213), gateway-ab (9201)
[net_b (internal)] : gateway-ab (9201), node-b1 (9221), node-b2 (9222), gateway-bc (9202)
[net_c (internal)] : gateway-bc (9202), node-c1 (9231), node-c2 (9232), node-c3 (9233)

Direct IP unreachable pairs:
  node-a1 <-> node-b1 (different isolated bridge networks)
  node-a1 <-> node-c1 (different isolated bridge networks)
  node-c1 <-> node-a1 (different isolated bridge networks)

Gateway connectivity path:
  node-a1 -> gateway-ab -> node-b1 -> gateway-bc -> node-c1
EOF

echo "Starting restricted underlay Docker topology..."
docker compose -f "$COMPOSE_FILE" up -d --build
sleep 5

MATRIX="$OUT_DIR/reachability-matrix.csv"
echo "from_service,to_host,to_port,expected,actual" > "$MATRIX"
FAIL=0

check_pair() {
  local from="$1" to_host="$2" to_port="$3" expected="$4"
  local actual="UNREACHABLE"
  if docker compose -f "$COMPOSE_FILE" exec -T "$from" sh -c "nc -z -w 2 $to_host $to_port" >/dev/null 2>&1; then
    actual="REACHABLE"
  fi
  echo "${from},${to_host},${to_port},${expected},${actual}" >> "$MATRIX"
  echo "  ${from} -> ${to_host}:${to_port}: ${actual} (expected ${expected})"
  if [ "$actual" != "$expected" ]; then
    FAIL=1
  fi
}

echo "Checking IP reachability matrix..."
check_pair node-a1 gateway-ab 9201 REACHABLE
check_pair gateway-ab node-b1 9221 REACHABLE
check_pair gateway-bc node-c1 9231 REACHABLE
check_pair node-a1 node-b1 9221 UNREACHABLE
check_pair node-a1 node-c1 9231 UNREACHABLE
check_pair node-c1 node-a1 9211 UNREACHABLE

docker compose -f "$COMPOSE_FILE" logs --no-color > "$OUT_DIR/underlay-nodes.log" 2>&1 || true

if [ "$FAIL" -ne 0 ]; then
  echo "FAIL: reachability matrix mismatch" >&2
  exit 1
fi

echo "PASS: restricted underlay verified (3 REACHABLE + 3 UNREACHABLE)"
echo "Artifacts saved to $OUT_DIR"
