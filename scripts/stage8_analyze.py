#!/usr/bin/env python3
import argparse
import csv
import hashlib
import json
import math
import os
import sys
from collections import defaultdict

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt


def percentile_linear(sorted_vals, p):
    n = len(sorted_vals)
    if n == 0:
        return None
    if n == 1:
        return float(sorted_vals[0])
    pos = (p / 100.0) * (n - 1)
    lo = int(math.floor(pos))
    hi = int(math.ceil(pos))
    if lo == hi:
        return float(sorted_vals[lo])
    frac = pos - lo
    return float(sorted_vals[lo] + frac * (sorted_vals[hi] - sorted_vals[lo]))


def compute_stats(values, total_n=None, ok_n=None):
    vals = sorted(float(v) for v in values)
    n = len(vals)
    t_n = n if total_n is None else int(total_n)
    o_n = n if ok_n is None else int(ok_n)
    sr = (100.0 * o_n / t_n) if t_n > 0 else 0.0
    if n == 0:
        return {
            "n": t_n,
            "n_ok": o_n,
            "success_rate_pct": sr,
            "min": None,
            "q25": None,
            "median": None,
            "q75": None,
            "iqr": None,
            "mean": None,
            "std": None,
            "max": None,
            "p95": None,
            "outliers_iqr": 0,
        }
    mean_val = sum(vals) / n
    if n > 1:
        var = sum((x - mean_val) ** 2 for x in vals) / (n - 1)
        std_val = math.sqrt(var)
    else:
        std_val = 0.0
    q25 = percentile_linear(vals, 25.0)
    med = percentile_linear(vals, 50.0)
    q75 = percentile_linear(vals, 75.0)
    iqr = q75 - q25
    lo_fence = q25 - 1.5 * iqr
    hi_fence = q75 + 1.5 * iqr
    outliers = sum(1 for x in vals if x < lo_fence or x > hi_fence)
    p95 = percentile_linear(vals, 95.0) if n >= 20 else None
    return {
        "n": t_n,
        "n_ok": o_n,
        "success_rate_pct": sr,
        "min": vals[0],
        "q25": q25,
        "median": med,
        "q75": q75,
        "iqr": iqr,
        "mean": mean_val,
        "std": std_val,
        "max": vals[-1],
        "p95": p95,
        "outliers_iqr": outliers,
    }


def fmt_num(val, digits=2):
    if val is None:
        return "N/A (n<20)"
    return f"{val:.{digits}f}"


def run_self_test():
    st5 = compute_stats([1, 2, 3, 4, 5])
    assert st5["p95"] is None, "p95 must be None for n=5"
    assert st5["median"] == 3.0
    assert st5["mean"] == 3.0

    st19 = compute_stats(list(range(1, 20)))
    assert st19["p95"] is None, "p95 must be None for n=19"

    st20 = compute_stats(list(range(1, 21)))
    assert st20["p95"] is not None, "p95 must be computed for n=20"
    assert abs(st20["p95"] - 19.05) < 1e-6

    st_out = compute_stats([1, 2, 2, 3, 3, 4, 4, 5, 5, 1000])
    assert st_out["max"] == 1000.0, "outliers must not be dropped"
    assert st_out["outliers_iqr"] == 1, f"expected 1 outlier, got {st_out['outliers_iqr']}"
    print("stage8_analyze.py self-test: PASS")


def verify_manifest(in_dir):
    man_path = os.path.join(in_dir, "manifest.json")
    if not os.path.isfile(man_path):
        raise FileNotFoundError(f"manifest not found: {man_path}")
    with open(man_path, "r", encoding="utf-8") as f:
        man = json.load(f)
    for art in man.get("artifacts", []):
        rel = art["path"]
        full = os.path.join(in_dir, rel)
        if not os.path.isfile(full):
            raise FileNotFoundError(f"missing artifact from manifest: {rel}")
        h = hashlib.sha256()
        with open(full, "rb") as af:
            h.update(af.read())
        actual = h.hexdigest()
        if art.get("sha256") and actual != art["sha256"]:
            raise ValueError(f"sha256 mismatch for {rel}: expected {art['sha256']}, got {actual}")
    return man


def read_csv_dicts(path):
    with open(path, "r", encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f))


def write_csv_and_md(headers, rows, csv_path, md_path, title):
    with open(csv_path, "w", encoding="utf-8", newline="") as f:
        w = csv.writer(f)
        w.writerow(headers)
        for r in rows:
            w.writerow(r)
    with open(md_path, "w", encoding="utf-8") as f:
        f.write(f"# {title}\n\n")
        f.write("| " + " | ".join(headers) + " |\n")
        f.write("|" + "|".join(["---"] * len(headers)) + "|\n")
        for r in rows:
            f.write("| " + " | ".join(str(x) for x in r) + " |\n")


def save_fig(fig, charts_dir, name):
    fig.tight_layout()
    fig.savefig(os.path.join(charts_dir, f"{name}.png"), dpi=300, bbox_inches="tight")
    fig.savefig(os.path.join(charts_dir, f"{name}.svg"), bbox_inches="tight")
    plt.close(fig)


def analyze(in_dir, out_dir):
    man = verify_manifest(in_dir)
    raw_dir = os.path.join(in_dir, "raw")
    tables_dir = os.path.join(out_dir, "tables")
    charts_dir = os.path.join(out_dir, "charts")
    os.makedirs(tables_dir, exist_ok=True)
    os.makedirs(charts_dir, exist_ok=True)

    time_base = man.get("time_base", "monotonic_ns")
    summary_rows = []

    def add_summary(scenario, metric, unit, tb, st, digits=2):
        summary_rows.append([
            scenario,
            metric,
            unit,
            tb,
            st["n"],
            st["n_ok"],
            f"{st['success_rate_pct']:.1f}%",
            fmt_num(st["min"], digits),
            fmt_num(st["q25"], digits),
            fmt_num(st["median"], digits),
            fmt_num(st["q75"], digits),
            fmt_num(st["mean"], digits),
            fmt_num(st["std"], digits),
            fmt_num(st["max"], digits),
            fmt_num(st["p95"], digits) if st["p95"] is not None else "N/A (n<20)",
            st["outliers_iqr"],
        ])

    conv_rows = read_csv_dicts(os.path.join(raw_dir, "convergence.csv"))
    lk_rows = read_csv_dicts(os.path.join(raw_dir, "lookups.csv"))
    schemes_order = ["star", "ring", "tree", "multi-seed"]
    conv_by_scheme = defaultdict(list)
    for r in conv_rows:
        conv_by_scheme[r["scheme"]].append(r)
    lk_by_scheme = defaultdict(list)
    for r in lk_rows:
        lk_by_scheme[r["scheme"]].append(r)

    boot_table = []
    for sc in schemes_order:
        cr = conv_by_scheme.get(sc, [])
        lr = lk_by_scheme.get(sc, [])
        conv_vals = [float(x["convergence_ms"]) for x in cr]
        conv_ok = sum(1 for x in cr if x["converged"] == "true")
        st_conv = compute_stats(conv_vals, len(cr), conv_ok)
        add_summary(f"S1 convergence ({sc})", "convergence_ms", "ms", time_base, st_conv, 1)

        lk_dur = [float(x["duration_ms"]) for x in lr]
        lk_rpc = [float(x["rpcs"]) for x in lr]
        lk_itr = [float(x["iters"]) for x in lr]
        lk_ok = sum(1 for x in lr if x["success"] == "true")
        st_dur = compute_stats(lk_dur, len(lr), lk_ok)
        st_rpc = compute_stats(lk_rpc, len(lr), lk_ok)
        st_itr = compute_stats(lk_itr, len(lr), lk_ok)
        add_summary(f"S2 lookup ({sc})", "duration_ms", "ms", time_base, st_dur, 2)
        add_summary(f"S2 lookup ({sc})", "rpcs", "count", "n/a", st_rpc, 2)
        add_summary(f"S2 lookup ({sc})", "iters", "count", "n/a", st_itr, 2)

        avg_cnt = cr[0]["avg_contacts"] if cr else "0"
        avg_bkt = cr[0]["avg_nonempty_buckets"] if cr else "0"
        nondeg = cr[0]["nondegeneracy_pass"] if cr else "false"
        boot_table.append([
            sc,
            f"{conv_ok}/{len(cr)}",
            fmt_num(st_conv["median"], 1),
            fmt_num(st_conv["mean"], 1),
            avg_cnt,
            avg_bkt,
            nondeg,
            f"{lk_ok}/{len(lr)}",
            fmt_num(st_rpc["mean"], 2),
            fmt_num(st_itr["mean"], 2),
            fmt_num(st_dur["median"], 2),
            fmt_num(st_dur["p95"], 2),
        ])

    write_csv_and_md(
        ["scheme", "conv_ok", "conv_med_ms", "conv_mean_ms", "avg_contacts", "avg_buckets", "nondegen", "lookup_ok", "rpcs_mean", "iters_mean", "dur_med_ms", "dur_p95_ms"],
        boot_table,
        os.path.join(tables_dir, "bootstrap_comparison.csv"),
        os.path.join(tables_dir, "bootstrap_comparison.md"),
        "Сравнение bootstrap-схем (N=20, K=4, ALPHA=3)",
    )

    msg_rows = read_csv_dicts(os.path.join(raw_dir, "messages.csv"))
    build_vals = [float(x["tunnel_build_ms"]) for x in msg_rows if x["build_ok"] == "true"]
    first_vals = [float(x["first_message_ms"]) for x in msg_rows if x["first_delivered"] == "true"]
    est_vals = [float(x["established_message_ms"]) for x in msg_rows if x["established_delivered"] == "true"]
    add_summary("S3 tunnel/messages", "tunnel_build_ms", "ms", time_base, compute_stats(build_vals, len(msg_rows), len(build_vals)), 2)
    add_summary("S3 tunnel/messages", "first_message_ms", "ms", time_base, compute_stats(first_vals, len(msg_rows), len(first_vals)), 2)
    add_summary("S3 tunnel/messages", "established_message_ms", "ms", time_base, compute_stats(est_vals, len(msg_rows), len(est_vals)), 2)

    fk_rows = read_csv_dicts(os.path.join(raw_dir, "failures_keeper.csv"))
    fk_ok = [float(x["duration_ms"]) for x in fk_rows if x["success"] == "true"]
    add_summary("S4 keeper_failure", "find_value_duration_ms", "ms", time_base, compute_stats(fk_ok, len(fk_rows), len(fk_ok)), 2)

    fl_rows = read_csv_dicts(os.path.join(raw_dir, "failures_lookup.csv"))
    fl_ok = [float(x["duration_ms"]) for x in fl_rows if x["success"] == "true"]
    add_summary("S5 lookup_candidate_failure", "find_node_duration_ms", "ms", time_base, compute_stats(fl_ok, len(fl_rows), len(fl_ok)), 2)

    fr_rows = read_csv_dicts(os.path.join(raw_dir, "failures_relay.csv"))
    pool_rows = [x for x in fr_rows if x["mode"] == "pool_switch"]
    reb_rows = [x for x in fr_rows if x["mode"] == "rebuild"]
    pool_ok = [x for x in pool_rows if x["delivered"] == "true"]
    reb_ok = [x for x in reb_rows if x["delivered"] == "true"]
    add_summary("S6 relay_failure (pool_switch)", "detect_ms", "ms", time_base, compute_stats([float(x["detect_ms"]) for x in pool_ok], len(pool_rows), len(pool_ok)), 2)
    add_summary("S6 relay_failure (pool_switch)", "switch_ms", "ms", time_base, compute_stats([float(x["switch_ms"]) for x in pool_ok], len(pool_rows), len(pool_ok)), 2)
    add_summary("S6 relay_failure (pool_switch)", "total_ms", "ms", time_base, compute_stats([float(x["total_ms"]) for x in pool_ok], len(pool_rows), len(pool_ok)), 2)
    add_summary("S6 relay_failure (rebuild)", "detect_ms", "ms", time_base, compute_stats([float(x["detect_ms"]) for x in reb_ok], len(reb_rows), len(reb_ok)), 2)
    add_summary("S6 relay_failure (rebuild)", "recovery_ms", "ms", time_base, compute_stats([float(x["recovery_ms"]) for x in reb_ok], len(reb_rows), len(reb_ok)), 2)
    add_summary("S6 relay_failure (rebuild)", "total_ms", "ms", time_base, compute_stats([float(x["total_ms"]) for x in reb_ok], len(reb_rows), len(reb_ok)), 2)

    file_rows = read_csv_dicts(os.path.join(raw_dir, "files.csv"))
    size_order = ["1KiB", "64KiB", "256KiB", "1MiB"]
    files_by_size = defaultdict(list)
    for r in file_rows:
        files_by_size[r["size_label"]].append(r)
    file_table = []
    for sz in size_order:
        fr = files_by_size.get(sz, [])
        ok_list = [x for x in fr if x["sha256_ok"] == "true" and x["status"] == "delivered"]
        st_dur = compute_stats([float(x["duration_ms"]) for x in ok_list], len(fr), len(ok_list))
        st_gp = compute_stats([float(x["goodput_kbps"]) for x in ok_list], len(fr), len(ok_list))
        st_ov = compute_stats([float(x["overhead_ratio"]) for x in ok_list], len(fr), len(ok_list))
        add_summary(f"S7 file ({sz})", "duration_ms", "ms", time_base, st_dur, 2)
        add_summary(f"S7 file ({sz})", "goodput_kib_s", "KiB/s", time_base, st_gp, 1)
        add_summary(f"S7 file ({sz})", "overhead_ratio", "ratio", "n/a", st_ov, 3)
        file_table.append([
            sz,
            f"{len(ok_list)}/{len(fr)}",
            fmt_num(st_dur["median"], 1),
            fmt_num(st_dur["mean"], 1),
            fmt_num(st_gp["min"], 1),
            fmt_num(st_gp["median"], 1),
            fmt_num(st_gp["max"], 1),
            fmt_num(st_ov["mean"], 3),
        ])

    write_csv_and_md(
        ["size", "sha256_ok", "dur_med_ms", "dur_mean_ms", "goodput_min_kib_s", "goodput_med_kib_s", "goodput_max_kib_s", "overhead_mean"],
        file_table,
        os.path.join(tables_dir, "files_summary.csv"),
        os.path.join(tables_dir, "files_summary.md"),
        "Передача файлов поверх E2E-туннеля (3 ретранслятора, chunk=32 KiB)",
    )

    rp_rows = read_csv_dicts(os.path.join(raw_dir, "relay_profile.csv"))
    rp_table = []
    rp_by_mode = defaultdict(list)
    for r in rp_rows:
        rp_by_mode[r["mode"]].append(r)
    for mode in ["random", "rating"]:
        rr = rp_by_mode.get(mode, [])
        b_ok = sum(1 for x in rr if x["build_ok"] == "true")
        d_ok = sum(1 for x in rr if x["delivered"] == "true")
        deg_picks = sum(int(x["degraded_relays_in_route"]) for x in rr)
        tot_picks = 3 * len(rr)
        deg_pct = (100.0 * deg_picks / tot_picks) if tot_picks > 0 else 0.0
        st_all = compute_stats([float(x["duration_ms"]) for x in rr], len(rr), d_ok)
        add_summary(f"S8 relay_profile ({mode})", "attempt_duration_ms", "ms", time_base, st_all, 2)
        rp_table.append([
            mode,
            len(rr),
            f"{b_ok}/{len(rr)} ({100.0*b_ok/len(rr):.1f}%)" if rr else "0/0",
            f"{d_ok}/{len(rr)} ({100.0*d_ok/len(rr):.1f}%)" if rr else "0/0",
            f"{deg_pct:.1f}%",
            fmt_num(st_all["median"], 1),
            fmt_num(st_all["mean"], 1),
            fmt_num(st_all["p95"], 1),
        ])

    write_csv_and_md(
        ["mode", "n", "build_ok", "deliver_ok", "degraded_pick_pct", "dur_med_ms", "dur_mean_ms", "dur_p95_ms"],
        rp_table,
        os.path.join(tables_dir, "relay_profile_comparison.csv"),
        os.path.join(tables_dir, "relay_profile_comparison.md"),
        "Сравнение выбора ретрансляторов random vs rating (6 отказавших узлов)",
    )

    syb_rows = read_csv_dicts(os.path.join(raw_dir, "sybil_bucket.csv"))
    ecl_rows = read_csv_dicts(os.path.join(raw_dir, "eclipse_lookup.csv"))
    for mode in ["off", "on"]:
        sr = [float(x["capture_pct"]) for x in syb_rows if x["mode"] == mode]
        add_summary(f"S10 sybil_bucket ({mode})", "capture_pct", "pct", "n/a", compute_stats(sr, len(sr), len(sr)), 1)
        er = [x for x in ecl_rows if x["mode"] == mode]
        e_ok = sum(1 for x in er if x["success"] == "true")
        add_summary(f"S10 eclipse_lookup ({mode})", "duration_ms", "ms", time_base, compute_stats([float(x["duration_ms"]) for x in er], len(er), e_ok), 2)
        add_summary(f"S10 eclipse_lookup ({mode})", "rpcs", "count", "n/a", compute_stats([float(x["rpcs"]) for x in er], len(er), e_ok), 2)

    netem_path = os.path.join(raw_dir, "netem.csv")
    netem_rows = []
    if os.path.isfile(netem_path):
        netem_rows = read_csv_dicts(netem_path)
        nt_table = []
        for r in netem_rows:
            nt_table.append([
                r["profile"],
                r["netem_args"],
                r["lookup_ok"],
                r["lookup_dur_med_ms"],
                r["lookup_dur_p95_ms"],
                r["file_64k_ok"],
                r["file_64k_goodput_med_kbps"],
            ])
        write_csv_and_md(
            ["profile", "netem_args", "lookup_ok", "lookup_med_ms", "lookup_p95_ms", "file_64k_ok", "goodput_med_kib_s"],
            nt_table,
            os.path.join(tables_dir, "netem_summary.csv"),
            os.path.join(tables_dir, "netem_summary.md"),
            "Управляемая деградация сети tc/netem",
        )

    sec_path = os.path.join(raw_dir, "security_negative.json")
    if os.path.isfile(sec_path):
        passed = []
        failed = []
        with open(sec_path, "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                ev = json.loads(line)
                if ev.get("Test"):
                    if ev.get("Action") == "pass":
                        passed.append(f"{ev.get('Package')}::{ev.get('Test')}")
                    elif ev.get("Action") == "fail":
                        failed.append(f"{ev.get('Package')}::{ev.get('Test')}")
        with open(os.path.join(tables_dir, "security_negative_summary.md"), "w", encoding="utf-8") as f:
            f.write("# Негативные криптографические и replay-тесты (S11)\n\n")
            f.write(f"- **PASS:** {len(passed)}\n")
            f.write(f"- **FAIL:** {len(failed)}\n\n")
            for t in sorted(set(passed)):
                f.write(f"- `PASS` `{t}`\n")

    write_csv_and_md(
        ["scenario", "metric", "unit", "time_base", "n", "n_ok", "success_rate", "min", "q25", "median", "q75", "mean", "std", "max", "p95", "outliers_iqr"],
        summary_rows,
        os.path.join(tables_dir, "summary_stats.csv"),
        os.path.join(tables_dir, "summary_stats.md"),
        "Сводная статистическая таблица этапа 8 (E8-5, E8-7)",
    )

    fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
    rpc_data = [[float(x["rpcs"]) for x in lk_by_scheme[sc]] for sc in schemes_order]
    dur_data = [[float(x["duration_ms"]) for x in lk_by_scheme[sc]] for sc in schemes_order]
    axes[0].boxplot(rpc_data, tick_labels=schemes_order, showmeans=True)
    axes[0].set_title("Число RPC на FIND_NODE lookup (n=30)")
    axes[0].set_ylabel("RPC, шт.")
    axes[0].grid(axis="y", alpha=0.3)
    axes[1].boxplot(dur_data, tick_labels=schemes_order, showmeans=True)
    axes[1].set_title("Длительность FIND_NODE lookup (n=30)")
    axes[1].set_ylabel("Длительность, мс")
    axes[1].grid(axis="y", alpha=0.3)
    save_fig(fig, charts_dir, "fig1_bootstrap_comparison")

    fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
    axes[0].boxplot([build_vals, first_vals, est_vals], tick_labels=["Построение\nтуннеля", "1-е сообщение\n(build+E2E)", "Установленная\nE2E-сессия"], showmeans=True)
    axes[0].set_title("Задержка туннеля и сообщений (n=30)")
    axes[0].set_ylabel("Время, мс")
    axes[0].grid(axis="y", alpha=0.3)

    r_labels = ["Detect\n(pool)", "Switch\n(pool)", "Total\n(pool)", "Detect\n(rebuild)", "Rebuild\n(new route)", "Total\n(rebuild)"]
    r_series = [
        [float(x["detect_ms"]) for x in pool_ok],
        [float(x["switch_ms"]) for x in pool_ok],
        [float(x["total_ms"]) for x in pool_ok],
        [float(x["detect_ms"]) for x in reb_ok],
        [float(x["recovery_ms"]) for x in reb_ok],
        [float(x["total_ms"]) for x in reb_ok],
    ]
    meds = [compute_stats(s)["median"] or 0.0 for s in r_series]
    lows = [max(0.0, (compute_stats(s)["median"] or 0.0) - (compute_stats(s)["min"] or 0.0)) for s in r_series]
    highs = [max(0.0, (compute_stats(s)["max"] or 0.0) - (compute_stats(s)["median"] or 0.0)) for s in r_series]
    x_pos = list(range(len(r_labels)))
    axes[1].bar(x_pos, meds, yerr=[lows, highs], capsize=4, color=["#4C78A8", "#4C78A8", "#2B5C8F", "#F58518", "#F58518", "#D95F02"])
    axes[1].set_xticks(x_pos)
    axes[1].set_xticklabels(r_labels, fontsize=8)
    axes[1].set_title("Отказ ретранслятора: медиана и min–max (n=10)")
    axes[1].set_ylabel("Время, мс")
    axes[1].grid(axis="y", alpha=0.3)
    save_fig(fig, charts_dir, "fig2_messages_and_recovery")

    fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
    gp_med, gp_lo, gp_hi = [], [], []
    ov_mean, ov_std = [], []
    for sz in size_order:
        ok_list = [x for x in files_by_size[sz] if x["sha256_ok"] == "true"]
        st_gp = compute_stats([float(x["goodput_kbps"]) for x in ok_list])
        st_ov = compute_stats([float(x["overhead_ratio"]) for x in ok_list])
        gp_med.append(st_gp["median"] or 0.0)
        gp_lo.append(max(0.0, (st_gp["median"] or 0.0) - (st_gp["min"] or 0.0)))
        gp_hi.append(max(0.0, (st_gp["max"] or 0.0) - (st_gp["median"] or 0.0)))
        ov_mean.append(st_ov["mean"] or 0.0)
        ov_std.append(st_ov["std"] or 0.0)
    x_sz = list(range(len(size_order)))
    axes[0].bar(x_sz, gp_med, yerr=[gp_lo, gp_hi], capsize=4, color="#54A24B")
    axes[0].set_xticks(x_sz)
    axes[0].set_xticklabels(size_order)
    axes[0].set_title("Goodput файла поверх E2E (медиана, min–max, n=5)")
    axes[0].set_ylabel("Goodput, KiB/s")
    axes[0].grid(axis="y", alpha=0.3)
    axes[1].bar(x_sz, ov_mean, yerr=ov_std, capsize=4, color="#E45756")
    axes[1].set_xticks(x_sz)
    axes[1].set_xticklabels(size_order)
    axes[1].set_title("Доля служебного трафика (среднее ± std, n=5)")
    axes[1].set_ylabel("Overhead ratio")
    axes[1].grid(axis="y", alpha=0.3)
    save_fig(fig, charts_dir, "fig3_file_transfer")

    fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
    modes = ["random", "rating"]
    deliv_pct = []
    deg_pcts = []
    dur_lists = []
    for m in modes:
        rr = rp_by_mode[m]
        deliv_pct.append(100.0 * sum(1 for x in rr if x["delivered"] == "true") / len(rr))
        deg_pcts.append(100.0 * sum(int(x["degraded_relays_in_route"]) for x in rr) / (3 * len(rr)))
        dur_lists.append([float(x["duration_ms"]) for x in rr])
    xm = [0, 1]
    w_bar = 0.35
    axes[0].bar([i - w_bar / 2 for i in xm], deliv_pct, width=w_bar, label="Доставлено, %", color="#54A24B")
    axes[0].bar([i + w_bar / 2 for i in xm], deg_pcts, width=w_bar, label="Выбор отказавших, %", color="#E45756")
    axes[0].set_xticks(xm)
    axes[0].set_xticklabels(modes)
    axes[0].set_ylim(0, 110)
    axes[0].set_title("Выбор ретрансляторов: random vs rating (n=30)")
    axes[0].set_ylabel("Доля, %")
    axes[0].legend()
    axes[0].grid(axis="y", alpha=0.3)
    axes[1].boxplot(dur_lists, tick_labels=["random\n(быстрый отказ)", "rating\n(успешная доставка)"], showmeans=True)
    axes[1].set_title("Длительность попытки (n=30)")
    axes[1].set_ylabel("Время, мс")
    axes[1].grid(axis="y", alpha=0.3)
    save_fig(fig, charts_dir, "fig4_relay_profile")

    if netem_rows:
        fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
        profs = [r["profile"] for r in netem_rows]
        lk_med = [float(r["lookup_dur_med_ms"]) for r in netem_rows]
        lk_p95 = [float(r["lookup_dur_p95_ms"]) for r in netem_rows]
        gp_net = [float(r["file_64k_goodput_med_kbps"]) for r in netem_rows]
        xp = list(range(len(profs)))
        axes[0].bar([i - 0.18 for i in xp], lk_med, width=0.35, label="Медиана", color="#4C78A8")
        axes[0].bar([i + 0.18 for i in xp], lk_p95, width=0.35, label="p95 (n=30)", color="#F58518")
        axes[0].set_xticks(xp)
        axes[0].set_xticklabels(profs, fontsize=8)
        axes[0].set_title("Влияние tc/netem на длительность lookup")
        axes[0].set_ylabel("Время, мс")
        axes[0].legend()
        axes[0].grid(axis="y", alpha=0.3)
        axes[1].bar(xp, gp_net, color="#54A24B")
        axes[1].set_xticks(xp)
        axes[1].set_xticklabels(profs, fontsize=8)
        axes[1].set_title("Влияние tc/netem на goodput файла 64 KiB (n=5)")
        axes[1].set_ylabel("Goodput, KiB/s")
        axes[1].grid(axis="y", alpha=0.3)
        save_fig(fig, charts_dir, "fig5_netem_degradation")

    fig, axes = plt.subplots(1, 2, figsize=(11, 4.5))
    syb_off = [float(x["capture_pct"]) for x in syb_rows if x["mode"] == "off"]
    syb_on = [float(x["capture_pct"]) for x in syb_rows if x["mode"] == "on"]
    axes[0].bar(["off\n(max=0)", "on\n(max=1)"], [compute_stats(syb_off)["mean"], compute_stats(syb_on)["mean"]], color=["#E45756", "#54A24B"])
    axes[0].set_ylim(0, 115)
    axes[0].set_title("Sybil-захват k-bucket из одной /24 (n=20)")
    axes[0].set_ylabel("Захват слотов, %")
    axes[0].grid(axis="y", alpha=0.3)

    ecl_off_rows = [x for x in ecl_rows if x["mode"] == "off"]
    ecl_on_rows = [x for x in ecl_rows if x["mode"] == "on"]
    ecl_off_pct = 100.0 * sum(1 for x in ecl_off_rows if x["success"] == "true") / len(ecl_off_rows)
    ecl_on_pct = 100.0 * sum(1 for x in ecl_on_rows if x["success"] == "true") / len(ecl_on_rows)
    axes[1].bar(["off\n(disjoint=1)", "on\n(disjoint=2)"], [ecl_off_pct, ecl_on_pct], color=["#F58518", "#4C78A8"])
    axes[1].set_ylim(0, 100)
    axes[1].set_title("Успешность Eclipse lookup (n=30)")
    axes[1].set_ylabel("Успех, %")
    axes[1].grid(axis="y", alpha=0.3)
    save_fig(fig, charts_dir, "fig6_sybil_eclipse")

    print(f"stage8_analyze.py complete: tables={tables_dir}, charts={charts_dir}")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--input", default="results/8")
    parser.add_argument("--output", default="results/8")
    parser.add_argument("--self-test", action="store_true")
    args = parser.parse_args()
    if args.self_test:
        run_self_test()
        return
    analyze(args.input, args.output)


if __name__ == "__main__":
    main()
