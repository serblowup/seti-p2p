#!/usr/bin/env bash
# E7-5: Restricted underlay verification using isolated Docker networks.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

COMPOSE_FILE="docker-compose.underlay.yml"
OUT_DIR="${OUT_DIR:-results/7/underlay}"
mkdir -p "$OUT_DIR"

cleanup() {
  docker rm -f underlay-sender >/dev/null 2>&1 || true
  docker compose -f "$COMPOSE_FILE" down -v --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT INT TERM

# Save human-readable underlay topology diagram.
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

Overlay tunnel path:
  node-a1 -> gateway-ab -> node-b1 -> gateway-bc -> node-c1
EOF

echo "Starting restricted underlay Docker topology..."
docker compose -f "$COMPOSE_FILE" up -d --build
sleep 5

MATRIX="$OUT_DIR/reachability-matrix.csv"
echo "from_service,to_host,to_port,expected,actual" > "$MATRIX"

check_pair() {
  local from="$1" to_host="$2" to_port="$3" expected="$4"
  local actual="UNREACHABLE"
  if docker compose -f "$COMPOSE_FILE" exec -T "$from" sh -c "nc -z -w 2 $to_host $to_port" >/dev/null 2>&1; then
    actual="REACHABLE"
  fi
  echo "${from},${to_host},${to_port},${expected},${actual}" >> "$MATRIX"
  echo "  ${from} -> ${to_host}:${to_port}: ${actual} (expected ${expected})"
}

echo "Checking IP reachability matrix..."
check_pair node-a1 gateway-ab 9201 REACHABLE
check_pair gateway-ab node-b1 9221 REACHABLE
check_pair gateway-bc node-c1 9231 REACHABLE
check_pair node-a1 node-b1 9221 UNREACHABLE
check_pair node-a1 node-c1 9231 UNREACHABLE
check_pair node-c1 node-a1 9211 UNREACHABLE

# Extract node-c1 NodeID from its logs and send an E2E message from isolated node-a1.
DEST_ID=$(docker compose -f "$COMPOSE_FILE" logs node-c1 2>&1 | sed -n 's/.*node id: \([0-9a-f]\{64\}\).*/\1/p' | head -n1)
if [ -z "$DEST_ID" ]; then
  echo "ERROR: could not read node-c1 NodeID from logs" >&2
  exit 1
fi

echo "Sending E2E message across isolated networks (node-a1 -> node-c1=$DEST_ID)..."
# Omit /usr/local/bin/node because Dockerfile already sets ENTRYPOINT ["/usr/local/bin/node"];
# use timeout because cmd/node stays running on <-ctx.Done() after one-shot flags finish.
timeout 20 docker compose -f "$COMPOSE_FILE" run --rm --no-deps -T \
  --name underlay-sender \
  -e SETI_LISTEN_PORT=19211 \
  -e SETI_ADVERTISE_HOST=underlay-sender \
  node-a1 \
  -send-message-to "$DEST_ID" \
  -message-text "underlay-e2e-check" \
  -require-e2e \
  > "$OUT_DIR/underlay-delivery.log" 2>&1 || true

cat "$OUT_DIR/underlay-delivery.log"
echo "Artifacts saved to $OUT_DIR"
