#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

CMD=${1:-stand}
NODES=${NODES:-20}
K=${K:-4}
ALPHA=${ALPHA:-3}
SCHEME=${SCHEME:-star}
SCHEMES=${SCHEMES:-star,ring,tree,multi-seed}
BASE_PORT=${BASE_PORT:-19101}
SEEDS=${SEEDS:-4}
RUNS=${RUNS:-5}
LOOKUP_RUNS=${LOOKUP_RUNS:-30}
OUT_DIR=${OUT_DIR:-}

EXT=""
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) EXT=".exe" ;;
esac

NODE_BIN="bin/node${EXT}"
STAND_BIN="bin/stand${EXT}"

mkdir -p bin results/6

go build -o "$NODE_BIN" ./cmd/node
go build -o "$STAND_BIN" ./cmd/stand

ARGS=(
  -cmd "$CMD"
  -node-bin "$NODE_BIN"
  -scheme "$SCHEME"
  -schemes "$SCHEMES"
  -nodes "$NODES"
  -k "$K"
  -alpha "$ALPHA"
  -base-port "$BASE_PORT"
  -seeds "$SEEDS"
  -runs "$RUNS"
  -lookup-runs "$LOOKUP_RUNS"
)
if [ -n "$OUT_DIR" ]; then
  ARGS+=(-out "$OUT_DIR")
fi

"$STAND_BIN" "${ARGS[@]}"
