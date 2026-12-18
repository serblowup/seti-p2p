#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

MODE="${1:-all}"
NODES="${NODES:-20}"
K="${K:-4}"
ALPHA="${ALPHA:-3}"
RUNS="${RUNS:-5}"
LOOKUP_RUNS="${LOOKUP_RUNS:-30}"
SEED="${SEED:-20261217}"
OUT_DIR="${OUT_DIR:-results/8}"
SCHEMES="${SCHEMES:-star,ring,tree,multi-seed}"

EXE=""
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) EXE=".exe" ;;
esac

mkdir -p bin "$OUT_DIR/raw"

collect_data() {
  go build -o "bin/node${EXE}" ./cmd/node
  go build -o "bin/stand${EXE}" ./cmd/stand
  "./bin/stand${EXE}" \
    -cmd stage8 \
    -node-bin "bin/node${EXE}" \
    -schemes "$SCHEMES" \
    -nodes "$NODES" \
    -k "$K" \
    -alpha "$ALPHA" \
    -runs "$RUNS" \
    -lookup-runs "$LOOKUP_RUNS" \
    -seed "$SEED" \
    -out "$OUT_DIR"

  go test -json ./internal/security/... ./tests/unit/... ./tests/integration/... \
    -run "TestAKE|TestSecureConn|TestSecurityNegative|TestSessionCounterExhausted|TestServerHandshakeTimeout|TestBootstrapPinnedNodeID" \
    -count=1 > "$OUT_DIR/raw/security_negative.json"
}

run_analyze() {
  if [ -f "scripts/stage8_analyze.py" ]; then
    PYTHON_BIN="python3"
    if ! command -v "$PYTHON_BIN" >/dev/null 2>&1; then
      PYTHON_BIN="python"
    fi
    "$PYTHON_BIN" scripts/stage8_analyze.py --input "$OUT_DIR" --output "$OUT_DIR"
  fi
}

case "$MODE" in
  collect)
    collect_data
    ;;
  analyze)
    run_analyze
    ;;
  all)
    collect_data
    run_analyze
    ;;
  *)
    echo "usage: $0 [collect|analyze|all]" >&2
    exit 1
    ;;
esac
