#!/usr/bin/env bash
# E7-1: Full regression check across Stages 1-7 with machine-readable JSON output.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

OUT_DIR="${OUT_DIR:-results/7}"
mkdir -p "$OUT_DIR"

echo "=== go build ./... ==="
go build ./...

echo "=== go vet ./... ==="
go vet ./...

echo "=== go test -json ./... -count=1 ==="
REPORT="$OUT_DIR/regression-report.json"
SUMMARY="$OUT_DIR/regression-summary.txt"

go test -json ./... -count=1 -timeout 300s > "$REPORT"

{
  echo "E7-1 Full Regression Summary"
  echo "Date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "Report: $REPORT"
  echo
  grep '"Action":"pass"' "$REPORT" | grep -v '"Test":' || true
} | tee "$SUMMARY"
