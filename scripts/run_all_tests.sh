#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

OUT_DIR="${OUT_DIR:-results/9}"
mkdir -p "$OUT_DIR"

REPORT_JSON="$OUT_DIR/test-report.json"
SUMMARY_TXT="$OUT_DIR/test-summary.txt"

LEAKED_KEYS=$(find . -maxdepth 4 -name '*.key' -not -path './state-*/*' -not -path './.git/*' 2>/dev/null || true)
if [ -n "$LEAKED_KEYS" ]; then
  echo "FAIL: private key files found in workspace:" >&2
  echo "$LEAKED_KEYS" >&2
  exit 1
fi

UNFMT=$(gofmt -l ./cmd ./internal ./tests)
if [ -n "$UNFMT" ]; then
  echo "FAIL: unformatted Go files:" >&2
  echo "$UNFMT" >&2
  exit 1
fi

go vet ./...
go build ./...

set +e
go test -json ./... -count=1 > "$REPORT_JSON"
TEST_RC=$?
set -e

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" -c "import sys" >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

"$PYTHON_BIN" - "$REPORT_JSON" "$SUMMARY_TXT" <<'PY'
import json, sys

report_path, summary_path = sys.argv[1], sys.argv[2]
pkg_status = {}
pkg_elapsed = {}
test_pass = 0
test_fail = 0
test_skip = 0

with open(report_path, "r", encoding="utf-8") as f:
    for line in f:
        line = line.strip()
        if not line:
            continue
        ev = json.loads(line)
        act = ev.get("Action")
        pkg = ev.get("Package", "")
        test = ev.get("Test", "")
        if test:
            if act == "pass":
                test_pass += 1
            elif act == "fail":
                test_fail += 1
            elif act == "skip":
                test_skip += 1
        elif pkg and act in ("pass", "fail", "skip"):
            pkg_status[pkg] = act
            pkg_elapsed[pkg] = ev.get("Elapsed", 0.0)

with open(summary_path, "w", encoding="utf-8") as out:
    out.write(f"tests: pass={test_pass} fail={test_fail} skip={test_skip}\n")
    for pkg in sorted(pkg_status):
        out.write(f"{pkg_status[pkg]:4s}  {pkg:35s}  {pkg_elapsed[pkg]:.3f}s\n")
PY

cat "$SUMMARY_TXT"

if [ "$TEST_RC" -ne 0 ]; then
  exit "$TEST_RC"
fi

"$PYTHON_BIN" scripts/stage8_analyze.py --self-test
echo "PASS: all checks and tests succeeded"
