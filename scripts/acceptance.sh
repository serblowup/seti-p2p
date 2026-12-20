#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

NODES="${NODES:-20}"
K="${K:-4}"
ALPHA="${ALPHA:-3}"
SCHEME="${SCHEME:-star}"
TS="$(date -u +%Y%m%d-%H%M%S)"
OUT_DIR="${OUT_DIR:-results/9/acceptance-${TS}}"

EXE=""
case "$(uname -s)" in
  MINGW*|MSYS*|CYGWIN*) EXE=".exe" ;;
esac

mkdir -p bin "$OUT_DIR"

go build -o "bin/node${EXE}" ./cmd/node
go build -o "bin/stand${EXE}" ./cmd/stand

"./bin/stand${EXE}" \
  -cmd stand \
  -node-bin "bin/node${EXE}" \
  -scheme "$SCHEME" \
  -nodes "$NODES" \
  -k "$K" \
  -alpha "$ALPHA" \
  -runs 1 \
  -out "$OUT_DIR/stand"

"./bin/stand${EXE}" \
  -cmd no-bootstrap \
  -nodes "$NODES" \
  -k "$K" \
  -alpha "$ALPHA" \
  -out "$OUT_DIR/no-bootstrap"

"./bin/stand${EXE}" \
  -cmd failures \
  -nodes "$NODES" \
  -k "$K" \
  -alpha "$ALPHA" \
  -runs 2 \
  -out "$OUT_DIR/failures"

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" -c "import sys" >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

"$PYTHON_BIN" - "$OUT_DIR" "$NODES" "$K" "$ALPHA" "$SCHEME" <<'PY'
import csv, json, os, sys
from datetime import datetime, timezone

out_dir, n, k, alpha, scheme = sys.argv[1], int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4]), sys.argv[5]

def read_csv(p):
    with open(p, "r", encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))

conv = read_csv(os.path.join(out_dir, "stand", "convergence.csv"))
nb = read_csv(os.path.join(out_dir, "no-bootstrap", "no-bootstrap.csv"))
fk = read_csv(os.path.join(out_dir, "failures", "keeper-failure.csv"))
fl = read_csv(os.path.join(out_dir, "failures", "lookup-candidate-failure.csv"))
fr = read_csv(os.path.join(out_dir, "failures", "relay-failure.csv"))

conv_ok = all(r["converged"] == "true" for r in conv) and len(conv) > 0
nb_fn = [r for r in nb if r["operation"] == "FIND_NODE"]
nb_fv = [r for r in nb if r["operation"] == "FIND_VALUE"]
nb_ok = all(r["success"] == "true" for r in nb) and len(nb_fn) > 0 and len(nb_fv) > 0
fk_ok = all(r["success"] == "true" for r in fk) and len(fk) > 0
fl_ok = all(r["success"] == "true" for r in fl) and len(fl) > 0
fr_ok = all(r["delivered"] == "true" and r["direct_fallback"] == "false" for r in fr) and len(fr) > 0

verdict = "PASS" if (conv_ok and nb_ok and fk_ok and fl_ok and fr_ok) else "FAIL"

summary = {
    "timestamp_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "out_dir": out_dir,
    "n": n,
    "k": k,
    "alpha": alpha,
    "scheme": scheme,
    "convergence_ok": conv_ok,
    "no_bootstrap_find_node": f"{sum(r['success']=='true' for r in nb_fn)}/{len(nb_fn)}",
    "no_bootstrap_find_value": f"{sum(r['success']=='true' for r in nb_fv)}/{len(nb_fv)}",
    "keeper_failure": f"{sum(r['success']=='true' for r in fk)}/{len(fk)}",
    "lookup_candidate_failure": f"{sum(r['success']=='true' for r in fl)}/{len(fl)}",
    "relay_failure_recovery": f"{sum(r['delivered']=='true' for r in fr)}/{len(fr)}",
    "direct_fallback_used": any(r["direct_fallback"] == "true" for r in fr),
    "verdict": verdict,
}

with open(os.path.join(out_dir, "acceptance-manifest.json"), "w", encoding="utf-8") as f:
    json.dump(summary, f, indent=2)

lines = [
    f"Acceptance Rehearsal Summary ({summary['timestamp_utc']})",
    f"Network: N={n}, K={k}, ALPHA={alpha}, scheme={scheme}",
    f"Cold start & convergence:    {'PASS' if conv_ok else 'FAIL'}",
    f"No-bootstrap FIND_NODE:      {summary['no_bootstrap_find_node']}",
    f"No-bootstrap FIND_VALUE:     {summary['no_bootstrap_find_value']}",
    f"Keeper failure (R=3):        {summary['keeper_failure']}",
    f"Lookup candidate failure:    {summary['lookup_candidate_failure']}",
    f"Relay failure recovery:      {summary['relay_failure_recovery']} (direct_fallback={summary['direct_fallback_used']})",
    f"OVERALL VERDICT:             {verdict}",
]
txt = "\n".join(lines) + "\n"
with open(os.path.join(out_dir, "acceptance-summary.txt"), "w", encoding="utf-8") as f:
    f.write(txt)
print(txt, end="")
if verdict != "PASS":
    sys.exit(1)
PY
