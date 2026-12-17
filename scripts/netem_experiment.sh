#!/usr/bin/env bash
# E7-6: Controlled network degradation experiment using Linux tc/netem.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

IFACE="${IFACE:-lo}"
OUT_DIR="${OUT_DIR:-results/7/netem}"
NODES="${NODES:-20}"
K="${K:-4}"
ALPHA="${ALPHA:-3}"
LOOKUP_RUNS="${LOOKUP_RUNS:-30}"
FILE_RUNS="${FILE_RUNS:-5}"

mkdir -p "$OUT_DIR"

if ! command -v tc >/dev/null 2>&1; then
  echo "ERROR: tc (iproute2) not found; run this script on Linux (e.g., Manjaro)" >&2
  exit 1
fi

# Always clear netem qdisc on exit so the loopback/network interface is never left degraded.
cleanup_netem() {
  tc qdisc del dev "$IFACE" root 2>/dev/null || true
}
trap cleanup_netem EXIT INT TERM

RAW_CSV="$OUT_DIR/netem-raw.csv"
SUMMARY_TXT="$OUT_DIR/netem-summary.txt"
echo "profile,netem_args,lookup_ok,lookup_dur_med_ms,lookup_dur_p95_ms,file_64k_ok,file_64k_goodput_med_kbps" > "$RAW_CSV"

run_profile() {
  local name="$1"
  shift
  local args="$*"

  cleanup_netem
  if [ -n "$args" ]; then
    echo "Applying netem profile '$name' on $IFACE: $args"
    tc qdisc add dev "$IFACE" root netem $args
  else
    echo "Running baseline profile '$name' on $IFACE (no netem)"
  fi

  local prof_dir="$OUT_DIR/$name"
  mkdir -p "$prof_dir"

  # Measure 30 control lookups on star N=20, K=4.
  NODES="$NODES" K="$K" ALPHA="$ALPHA" RUNS=1 LOOKUP_RUNS="$LOOKUP_RUNS" \
    SCHEMES=star OUT_DIR="$prof_dir/schemes" ./scripts/stage6_run.sh schemes

  # Measure 5 file transfers (64 KiB) over 3-relay E2E tunnel.
  NODES="$NODES" K="$K" ALPHA="$ALPHA" RUNS="$FILE_RUNS" \
    OUT_DIR="$prof_dir/files" ./scripts/stage6_run.sh files

  local l_row f_row l_ok l_med l_p95 f_ok f_gp
  l_row=$(tail -n +2 "$prof_dir/schemes/comparison.csv" | head -n1 || true)
  l_ok=$(echo "$l_row" | cut -d, -f12)
  l_med=$(echo "$l_row" | cut -d, -f17)
  l_p95=$(echo "$l_row" | cut -d, -f19)

  f_row=$(grep '^64KiB' "$prof_dir/files/file-transfer-summary.txt" | head -n1 || true)
  f_ok=$(echo "$f_row" | awk '{print $3}')
  f_gp=$(echo "$f_row" | awk '{print $5}')

  echo "${name},\"${args}\",${l_ok},${l_med},${l_p95},${f_ok},${f_gp}" >> "$RAW_CSV"
}

run_profile baseline ""
run_profile delay_25ms "delay 25ms 5ms"
run_profile loss_2pct "delay 10ms loss 2%"
run_profile degraded "delay 50ms 10ms loss 5%"

cleanup_netem

{
  echo "stage=7 E7-6 tc/netem degradation summary (iface=$IFACE, N=$NODES, K=$K)"
  echo
  column -t -s, "$RAW_CSV" 2>/dev/null || cat "$RAW_CSV"
} | tee "$SUMMARY_TXT"
