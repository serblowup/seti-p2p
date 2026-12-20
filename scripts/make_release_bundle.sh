#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

OUT_DIR="${OUT_DIR:-results/9}"
mkdir -p "$OUT_DIR"

PYTHON_BIN="python3"
if ! "$PYTHON_BIN" -c "import sys" >/dev/null 2>&1; then
  PYTHON_BIN="python"
fi

"$PYTHON_BIN" - "$OUT_DIR" <<'PY'
import glob
import hashlib
import json
import os
import platform
import subprocess
import sys
from datetime import datetime, timezone

out_dir = sys.argv[1]

def run_cmd(args, default="unknown"):
    try:
        out = subprocess.check_output(args, stderr=subprocess.DEVNULL).decode("utf-8", "replace").strip()
        return out if out else default
    except Exception:
        return default

def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()

patterns = [
    "go.mod",
    "go.sum",
    "requirements-analysis.txt",
    "Dockerfile",
    "docker-compose.yml",
    "docker-compose.underlay.yml",
    "README.md",
    "USERGUIDE.md",
    "PASSPORT.md",
    "AI-DECLARATION.md",
    ".github/workflows/ci.yml",
    "docs/*.md",
    "docs/sprints/*.md",
    "scripts/*.sh",
    "scripts/*.py",
    "experiments/*",
    "results/1/*",
    "results/4/*.pcap",
    "results/5/*.pcap",
    "results/5/*.csv",
    "results/5/*.txt",
    "results/6/manifest.json",
    "results/6/schemes/comparison.csv",
    "results/7/regression-summary.txt",
    "results/7/underlay/reachability-matrix.csv",
    "results/7/netem/netem-summary.txt",
    "results/8/manifest.json",
    "results/8/raw/*.csv",
    "results/8/tables/*.md",
    "results/8/charts/*.png",
    "results/9/test-summary.txt",
    "results/9/acceptance-*/acceptance-summary.txt",
]

files = set()
for pat in patterns:
    for p in glob.glob(pat):
        if os.path.isfile(p):
            files.add(p.replace("\\", "/"))

sorted_files = sorted(files)
sums_path = os.path.join(out_dir, "SHA256SUMS.txt")
manifest_path = os.path.join(out_dir, "release-manifest.json")

entries = []
with open(sums_path, "w", encoding="utf-8", newline="\n") as sf:
    for rel in sorted_files:
        digest = sha256_file(rel)
        size = os.path.getsize(rel)
        sf.write(f"{digest}  {rel}\n")
        entries.append({"path": rel, "bytes": size, "sha256": digest})

manifest = {
    "stage": 9,
    "generated_at_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "git_commit": run_cmd(["git", "rev-parse", "HEAD"]),
    "git_branch": run_cmd(["git", "rev-parse", "--abbrev-ref", "HEAD"]),
    "git_tag": run_cmd(["git", "describe", "--tags", "--always"]),
    "go_version": run_cmd(["go", "version"]),
    "python_version": platform.python_version(),
    "platform": platform.platform(),
    "artifact_count": len(entries),
    "sha256sums_file": sums_path.replace("\\", "/"),
    "artifacts": entries,
}

with open(manifest_path, "w", encoding="utf-8", newline="\n") as mf:
    json.dump(manifest, mf, indent=2)

print(f"Release bundle metadata generated: {len(entries)} artifacts -> {sums_path}, {manifest_path}")
PY
