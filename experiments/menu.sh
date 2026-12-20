#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

CASE="${1:-list}"
NODES="${NODES:-20}"
K="${K:-4}"
ALPHA="${ALPHA:-3}"
ALIAS="${ALIAS:-defense-key}"
MSG="${MSG:-defense-demo-message}"
MSG_SIZE="${MSG_SIZE:-32768}"
TARGET="${TARGET:-}"
KILL_COUNT="${KILL_COUNT:-1}"
RELAY_POS="${RELAY_POS:-last}"
MIN_RELAYS="${MIN_RELAYS:-3}"
MAX_HOPS="${MAX_HOPS:-5}"
TTL="${TTL:-180}"
PING_TIMEOUT_MS="${PING_TIMEOUT_MS:-5000}"
READ_TIMEOUT_MS="${READ_TIMEOUT_MS:-5000}"

EXE=""
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) EXE=".exe" ;;
esac

ensure_stand() {
  mkdir -p bin
  if [ ! -f "bin/stand${EXE}" ]; then
    go build -o "bin/stand${EXE}" ./cmd/stand
  fi
}

case "$CASE" in
  list)
    echo "Usage: [PARAMS...] ./experiments/menu.sh <1..16>"
    echo "  1:  ALIAS=mykey ./experiments/menu.sh 1"
    echo "  2:  MSG='hello' MSG_SIZE=32768 ./experiments/menu.sh 2"
    echo "  3:  TARGET=missing ./experiments/menu.sh 3"
    echo "  4:  ALPHA=6 ./experiments/menu.sh 4"
    echo "  5:  PING_TIMEOUT_MS=300 READ_TIMEOUT_MS=500 ./experiments/menu.sh 5"
    echo "  6:  K=2 ./experiments/menu.sh 6"
    echo "  7:  ./experiments/menu.sh 7"
    echo "  8:  KILL_COUNT=2 ./experiments/menu.sh 8"
    echo "  9:  RELAY_POS=first ./experiments/menu.sh 9"
    echo "  10: ./experiments/menu.sh 10"
    echo "  11: MIN_RELAYS=4 MAX_HOPS=6 ./experiments/menu.sh 11"
    echo "  12: ./experiments/menu.sh 12"
    echo "  13: ./experiments/menu.sh 13"
    echo "  14: ./experiments/menu.sh 14"
    echo "  15: TTL=3 ./experiments/menu.sh 15"
    echo "  16: ./experiments/menu.sh 16"
    ;;
  12)
    go test -v ./tests/unit/... -run "TestSecureConnReplayRejected|TestAKEReplayedSessionIDRejected|TestDedup" -count=1
    ;;
  13)
    go test -v ./tests/unit/... ./tests/integration/... -run "TestIdentityLoadRejectsMismatchedKeys|TestAKEWrongPeerID|TestBootstrapPinnedNodeID" -count=1
    ;;
  14)
    ensure_stand
    "./bin/stand${EXE}" -cmd no-bootstrap -nodes "$NODES" -k "$K" -alpha "$ALPHA" -out "results/9/perturb-no-bootstrap"
    ;;
  1|2|3|4|5|6|7|8|9|10|11|15|16)
    ensure_stand
    "./bin/stand${EXE}" -cmd perturb \
      -case "$CASE" \
      -nodes "$NODES" \
      -k "$K" \
      -alpha "$ALPHA" \
      -alias "$ALIAS" \
      -msg "$MSG" \
      -msg-size "$MSG_SIZE" \
      -target "$TARGET" \
      -kill-count "$KILL_COUNT" \
      -relay-pos "$RELAY_POS" \
      -min-relays "$MIN_RELAYS" \
      -max-hops "$MAX_HOPS" \
      -ttl "$TTL" \
      -ping-timeout-ms "$PING_TIMEOUT_MS" \
      -read-timeout-ms "$READ_TIMEOUT_MS"
    ;;
  *)
    echo "unknown menu case: $CASE (use list or 1..16)" >&2
    exit 1
    ;;
esac
