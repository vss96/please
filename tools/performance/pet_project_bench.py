#!/usr/bin/env python3
"""Generates a multi-rule Please pet project and benchmarks build speeds across all build types."""

import argparse
import hashlib
import json
import os
import random
import shutil
import statistics
import subprocess
import sys
import tempfile
import time


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def generate_pet_project(root: str, arcat_src: str, external_assets_dir: str, seed: int = 42, scale: int = 1) -> dict:
    """Generates a deterministic Please repository exercising all core build types.

    scale multiplies the number of packages in every section except remote_files (which is
    dominated by disk I/O and is unaffected by the rule/filegroup/parse code paths).
    """
    rng = random.Random(seed)
    if os.path.exists(root):
        shutil.rmtree(root)
    os.makedirs(root, exist_ok=True)

    # External blobs for offline remote_file(url="file://...") benchmarking
    if os.path.exists(external_assets_dir):
        shutil.rmtree(external_assets_dir)
    os.makedirs(external_assets_dir, exist_ok=True)

    # Copy arcat into repo so tarball() runs 100% offline with zero network jitter
    tools_bin = os.path.join(root, "tools_bin")
    os.makedirs(tools_bin, exist_ok=True)
    arcat_dst = os.path.join(tools_bin, "arcat")
    shutil.copy2(arcat_src, arcat_dst)
    os.chmod(arcat_dst, 0o755)
    with open(os.path.join(tools_bin, "BUILD"), "w") as f:
        f.write(
            'export_file(\n'
            '    name = "arcat",\n'
            '    src = "arcat",\n'
            '    binary = True,\n'
            '    visibility = ["PUBLIC"],\n'
            ')\n'
        )

    with open(os.path.join(root, ".plzconfig"), "w") as f:
        f.write(
            "[parse]\n"
            "BuildFileName = BUILD\n"
            "BuildFileName = BUILD.plz\n\n"
            "[build]\n"
            "ArcatTool = //tools_bin:arcat\n"
            "HashCheckers = sha1\n"
            "HashCheckers = sha256\n\n"
            "[cache]\n"
            "Dir =\n"
        )

    counts = {
        "packages": 1,
        "filegroups": 0,
        "hash_filegroups": 0,
        "text_and_config": 0,
        "remote_files": 0,
        "genrules_and_tarballs": 0,
        "parse_scale": 0,
    }

    # 1. //filegroups/... : 160 packages * 5 targets = 800 targets (leaf + chained + binary export_file)
    fg_pkgs = []
    for p in range(160 * scale):
        pkg_rel = f"filegroups/group_{p // 10}/pkg_{p}"
        pkg_dir = os.path.join(root, pkg_rel)
        os.makedirs(pkg_dir, exist_ok=True)
        srcs_a, srcs_b = [], []
        for s in range(6):
            fa = f"asset_{p}_a_{s}.txt"
            fb = f"asset_{p}_b_{s}.txt"
            with open(os.path.join(pkg_dir, fa), "w") as sf:
                sf.write(f"filegroup asset pkg={p} a={s}\n" * 64)
            with open(os.path.join(pkg_dir, fb), "w") as sf:
                sf.write(f"filegroup asset pkg={p} b={s}\n" * 64)
            srcs_a.append(fa)
            srcs_b.append(fb)
        script_name = f"run_{p}.sh"
        with open(os.path.join(pkg_dir, script_name), "w") as sf:
            sf.write("#!/bin/sh\necho ok\n")

        # Chain within groups of 10 so fg_bundle aggregates up to 120 files across packages
        prev_dep = f'["//{fg_pkgs[-1]}:fg_bundle"]' if (p % 10 != 0 and fg_pkgs) else "[]"
        with open(os.path.join(pkg_dir, "BUILD"), "w") as bf:
            bf.write(
                f'export_file(\n'
                f'    name = "run_bin",\n'
                f'    src = "{script_name}",\n'
                f'    binary = True,\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'filegroup(\n'
                f'    name = "fg_raw_a",\n'
                f'    srcs = {json.dumps(srcs_a)},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'filegroup(\n'
                f'    name = "fg_raw_b",\n'
                f'    srcs = {json.dumps(srcs_b)},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'filegroup(\n'
                f'    name = "fg_combined",\n'
                f'    srcs = [":fg_raw_a", ":fg_raw_b"],\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'filegroup(\n'
                f'    name = "fg_bundle",\n'
                f'    srcs = [":fg_combined"] + {prev_dep},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n'
            )
        fg_pkgs.append(pkg_rel)
        counts["packages"] += 1
        counts["filegroups"] += 5

    # 2. //hash_filegroups/... : 45 packages * 2 hash_filegroup targets * 15 files = 1,350 hashed files
    for p in range(45 * scale):
        pkg_rel = f"hash_filegroups/pkg_{p}"
        pkg_dir = os.path.join(root, pkg_rel)
        os.makedirs(pkg_dir, exist_ok=True)
        srcs_a, srcs_b = [], []
        for s in range(15):
            fa = f"static_{p}_a_{s}.css"
            fb = f"bundle_{p}_b_{s}.js"
            with open(os.path.join(pkg_dir, fa), "w") as sf:
                sf.write(f"/* css {p} {s} */\nbody {{ color: #{(p*17+s)%256:02x}00ff; }}\n" * 50)
            with open(os.path.join(pkg_dir, fb), "w") as sf:
                sf.write(f"// js {p} {s}\nconsole.log({p}, {s});\n" * 50)
            srcs_a.append(fa)
            srcs_b.append(fb)
        with open(os.path.join(pkg_dir, "BUILD"), "w") as bf:
            bf.write(
                f'hash_filegroup(\n'
                f'    name = "hashed_css",\n'
                f'    srcs = {json.dumps(srcs_a)},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'hash_filegroup(\n'
                f'    name = "hashed_js",\n'
                f'    srcs = {json.dumps(srcs_b)},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n'
            )
        counts["packages"] += 1
        counts["hash_filegroups"] += 2

    # 3. //text_and_config/... : 150 packages * 6 targets = 900 targets
    large_json_line = '{"service":"api","port":8080,"retries":3,"tags":["prod","fast","v2"]},'
    large_payload = "[\n" + "\n".join(["    " + large_json_line for _ in range(600)]) + "\n]\n"
    for p in range(150 * scale):
        pkg_rel = f"text_and_config/mod_{p // 10}/pkg_{p}"
        pkg_dir = os.path.join(root, pkg_rel)
        os.makedirs(pkg_dir, exist_ok=True)
        fg_dep = f"//filegroups/group_{p // 10}/pkg_{p}:fg_combined"
        with open(os.path.join(pkg_dir, "BUILD"), "w") as bf:
            bf.write(
                f'config_setting(\n'
                f'    name = "is_darwin",\n'
                f'    values = {{"os": "darwin"}},\n'
                f')\n\n'
                f'config_setting(\n'
                f'    name = "is_linux",\n'
                f'    values = {{"os": "linux"}},\n'
                f')\n\n'
                f'text_file(\n'
                f'    name = "platform_cfg",\n'
                f'    content = select({{\n'
                f'        ":is_darwin": "platform=darwin\\npkg={p}\\n",\n'
                f'        ":is_linux": "platform=linux\\npkg={p}\\n",\n'
                f'        "default": "platform=other\\npkg={p}\\n",\n'
                f'    }}),\n'
                f'    out = "platform_{p}.cfg",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'text_file(\n'
                f'    name = "stripped_doc",\n'
                f'    content = """\n'
                f'        # Generated configuration {p}\n'
                f'        owner = team_{p % 5}\n'
                f'        enabled = true\n'
                f'    """,\n'
                f'    strip = True,\n'
                f'    out = "stripped_{p}.ini",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'text_file(\n'
                f'    name = "big_manifest",\n'
                f'    content = {json.dumps(large_payload)},\n'
                f'    out = "manifest_{p}.json",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'text_file(\n'
                f'    name = "dep_locations",\n'
                f'    content = "cfg=$(location :platform_cfg)\\nassets=$(locations {fg_dep})\\n",\n'
                f'    deps = [":platform_cfg", "{fg_dep}"],\n'
                f'    out = "locations_{p}.txt",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n'
            )
        counts["packages"] += 1
        counts["text_and_config"] += 6

    # 4. //remote_files/... : 50 local file:// remote_file targets (2 MB each = 100 MB total, sha256 verified)
    rf_dir = os.path.join(root, "remote_files")
    os.makedirs(rf_dir, exist_ok=True)
    rf_rules = []
    unit = b"remote-artifact-payload-block-0123456789abcdef\n"
    repeats = (2 * 1024 * 1024) // len(unit) + 1
    base_chunk = (unit * repeats)[: 2 * 1024 * 1024]
    for r in range(50):
        header = f"artifact-{r:03d}:".encode("utf-8")
        blob = header + base_chunk[len(header) :]
        digest = sha256_bytes(blob)
        blob_path = os.path.abspath(os.path.join(external_assets_dir, f"artifact_{r:03d}.bin"))
        with open(blob_path, "wb") as af:
            af.write(blob)
        rf_rules.append(
            f'remote_file(\n'
            f'    name = "artifact_{r:03d}",\n'
            f'    url = "file://{blob_path}",\n'
            f'    out = "artifact_{r:03d}.bin",\n'
            f'    hashes = ["sha256:{digest}"],\n'
            f'    visibility = ["PUBLIC"],\n'
            f')\n'
        )
    with open(os.path.join(rf_dir, "BUILD"), "w") as bf:
        bf.write("\n".join(rf_rules))
    counts["packages"] += 1
    counts["remote_files"] += 50

    # 5. //genrules/... : 60 packages * 3 rules (4 underlying targets incl tarball)
    for p in range(60 * scale):
        pkg_rel = f"genrules/layer_{p // 10}/pkg_{p}"
        pkg_dir = os.path.join(root, pkg_rel)
        sub_dir = os.path.join(pkg_dir, "inputs")
        os.makedirs(sub_dir, exist_ok=True)
        for s in range(12):
            with open(os.path.join(sub_dir, f"in_{s}.dat"), "w") as sf:
                sf.write(f"data-block-{p}-{s}-" * 1024 + "\n")
        prev = (
            f"//genrules/layer_{(p - 1) // 10}/pkg_{p - 1}:stage1"
            if p % 10 != 0
            else f"//text_and_config/mod_{p // 10}/pkg_{p}:big_manifest"
        )
        with open(os.path.join(pkg_dir, "BUILD"), "w") as bf:
            bf.write(
                f'genrule(\n'
                f'    name = "stage1",\n'
                f'    srcs = glob(["inputs/*.dat"]),\n'
                f'    deps = ["{prev}"],\n'
                f'    outs = ["stage1_{p}.out", "stage1_{p}_idx.out"],\n'
                f'    optional_outs = ["*.meta"],\n'
                f'    tools = {{"cat": ["cat"]}},\n'
                f'    cmd = "$TOOLS_CAT $SRCS $(locations {prev}) > stage1_{p}.out && echo idx-{p} > stage1_{p}_idx.out && echo meta-{p} > build_{p}.meta",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'genrule(\n'
                f'    name = "stage2",\n'
                f'    srcs = {{\n'
                f'        "primary": [":stage1"],\n'
                f'        "manifest": ["//text_and_config/mod_{p // 10}/pkg_{p}:dep_locations"],\n'
                f'    }},\n'
                f'    outs = ["stage2_{p}.bundle"],\n'
                f'    tools = {{"cat": ["cat"]}},\n'
                f'    needs_transitive_deps = True,\n'
                f'    cmd = "$TOOLS_CAT $SRCS_PRIMARY $SRCS_MANIFEST > $OUT",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'tarball(\n'
                f'    name = "pkg_archive",\n'
                f'    srcs = [":stage1", ":stage2"],\n'
                f'    out = "pkg_{p}.tar.gz",\n'
                f'    subdir = "pkg_{p}",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n'
            )
        counts["packages"] += 1
        counts["genrules_and_tarballs"] += 3

    # 6. //parse_scale/... : 1000 packages * 3 targets = 3000 targets (default target names //x:x, dense deps, filegroups & text_files)
    scale_pkgs = []
    for p in range(1000 * scale):
        leaf = f"svc_{p}"
        pkg_rel = f"parse_scale/domain_{p // 25}/{leaf}"
        pkg_dir = os.path.join(root, pkg_rel)
        os.makedirs(pkg_dir, exist_ok=True)
        for s in range(6):
            with open(os.path.join(pkg_dir, f"src_{p}_{s}.txt"), "w") as sf:
                sf.write(f"svc={p} file={s}\n")
        deps = []
        if scale_pkgs:
            k = min(len(scale_pkgs), 10)
            chosen = rng.sample(scale_pkgs, k)
            deps = [f"//{c}:{os.path.basename(c)}" for c in chosen]
        with open(os.path.join(pkg_dir, "BUILD"), "w") as bf:
            bf.write(
                f'filegroup(\n'
                f'    name = "{leaf}_srcs",\n'
                f'    srcs = glob(["*.txt"]),\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'text_file(\n'
                f'    name = "{leaf}_info",\n'
                f'    content = "service={leaf}\\ndeps={len(deps)}\\n",\n'
                f'    out = "{leaf}.info",\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n\n'
                f'filegroup(\n'
                f'    name = "{leaf}",\n'
                f'    srcs = [":{leaf}_srcs", ":{leaf}_info"],\n'
                f'    exported_deps = {json.dumps(deps)},\n'
                f'    visibility = ["PUBLIC"],\n'
                f')\n'
            )
        scale_pkgs.append(pkg_rel)
        counts["packages"] += 1
        counts["parse_scale"] += 3

    counts["total_targets"] = (
        1
        + counts["filegroups"]
        + counts["hash_filegroups"]
        + counts["text_and_config"]
        + counts["remote_files"]
        + counts["genrules_and_tarballs"]
        + counts["parse_scale"]
    )
    return counts


def run_plz(plz_bin: str, repo_root: str, args: list, threads: int = 8) -> float:
    cmd = [
        plz_bin,
        "--repo_root",
        repo_root,
        "--num_threads",
        str(threads),
        "--plain_output",
    ] + args
    t0 = time.perf_counter()
    proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    elapsed = time.perf_counter() - t0
    if proc.returncode != 0:
        sys.stderr.write(f"Command failed ({proc.returncode}): {' '.join(cmd)}\n")
        sys.stderr.write(proc.stderr.decode("utf-8", errors="replace")[-4000:] + "\n")
        sys.exit(1)
    return elapsed


def clean_plz_out(repo_root: str):
    plz_out = os.path.join(repo_root, "plz-out")
    if os.path.exists(plz_out):
        shutil.rmtree(plz_out)


def benchmark_binary(plz_bin: str, repo_root: str, cold_runs: int, warm_runs: int, threads: int) -> dict:
    plz_bin = os.path.abspath(plz_bin)
    repo_root = os.path.abspath(repo_root)
    results = {}

    def record(name: str, samples: list):
        results[name] = {
            "median_s": round(statistics.median(samples), 4),
            "mean_s": round(statistics.mean(samples), 4),
            "min_s": round(min(samples), 4),
            "max_s": round(max(samples), 4),
            "samples": [round(x, 4) for x in samples],
        }
        print(
            f"  {name:34s}: median={results[name]['median_s']:.4f}s "
            f"(mean={results[name]['mean_s']:.4f}s, min={results[name]['min_s']:.4f}s, samples={results[name]['samples']})",
            flush=True,
        )

    # Warmup filesystem page cache once
    clean_plz_out(repo_root)
    run_plz(plz_bin, repo_root, ["query", "alltargets"], threads=threads)

    # 1. Parse / query alltargets
    samples = []
    for _ in range(warm_runs):
        samples.append(run_plz(plz_bin, repo_root, ["query", "alltargets"], threads=threads))
    record("1_parse_query_alltargets", samples)

    # 2. Cold filegroup + export_file build
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build", "//filegroups/..."], threads=threads))
    record("2_cold_filegroups", samples)

    # 3. Cold hash_filegroup build
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build", "//hash_filegroups/..."], threads=threads))
    record("3_cold_hash_filegroups", samples)

    # 4. Cold text_file + config_setting build
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build", "//text_and_config/..."], threads=threads))
    record("4_cold_text_and_config", samples)

    # 5. Cold remote_file (local file:// + sha256 verification) build
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build", "//remote_files/..."], threads=threads))
    record("5_cold_remote_files", samples)

    # 6. Cold genrule + tarball DAG build
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build", "//genrules/..."], threads=threads))
    record("6_cold_genrules_and_tarballs", samples)

    # 7. Full pet project cold build (all ~4,921 targets)
    all_targets = [
        "//filegroups/...",
        "//hash_filegroups/...",
        "//text_and_config/...",
        "//remote_files/...",
        "//genrules/...",
        "//parse_scale/...",
    ]
    samples = []
    for _ in range(cold_runs):
        clean_plz_out(repo_root)
        samples.append(run_plz(plz_bin, repo_root, ["build"] + all_targets, threads=threads))
    record("7_full_cold_build", samples)

    # 8. Full pet project warm incremental (no-op) build
    samples = []
    for _ in range(warm_runs):
        samples.append(run_plz(plz_bin, repo_root, ["build"] + all_targets, threads=threads))
    record("8_full_incremental_noop_build", samples)

    return results


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--plz", required=True, help="Path to plz binary to benchmark")
    parser.add_argument("--compare-plz", default="", help="Optional second plz binary to compare against --plz")
    parser.add_argument("--root", default="tree/pet_project", help="Directory to generate pet project in")
    parser.add_argument(
        "--external-assets",
        default=os.path.join(tempfile.gettempdir(), "please_pet_remote_assets"),
        help="Directory outside repo for file:// remote_file blobs",
    )
    parser.add_argument("--arcat", default="plz-out/bin/_please/arcat", help="Path to arcat binary")
    parser.add_argument("--skip-generate", action="store_true", help="Reuse existing generated pet project")
    parser.add_argument("--cold-runs", type=int, default=3, help="Number of iterations for cold build benchmarks")
    parser.add_argument("--warm-runs", type=int, default=5, help="Number of iterations for warm/parse benchmarks")
    parser.add_argument("--threads", type=int, default=8, help="Number of plz worker threads")
    parser.add_argument("--scale", type=int, default=1, help="Multiply the generated project size (1 = ~4,900 targets)")
    parser.add_argument("--output", default="", help="Optional JSON file to write benchmark results")
    args = parser.parse_args()

    counts = {}
    if not args.skip_generate:
        print(f"Generating pet project in {args.root} ...", flush=True)
        counts = generate_pet_project(args.root, args.arcat, args.external_assets, scale=args.scale)
        print(f"Generated: {json.dumps(counts)}", flush=True)

    print(f"\nBenchmarking baseline/primary binary: {args.plz}", flush=True)
    primary = benchmark_binary(args.plz, args.root, args.cold_runs, args.warm_runs, args.threads)

    payload = {"counts": counts, "primary": {"binary": args.plz, "results": primary}}

    if args.compare_plz:
        print(f"\nBenchmarking candidate binary: {args.compare_plz}", flush=True)
        candidate = benchmark_binary(args.compare_plz, args.root, args.cold_runs, args.warm_runs, args.threads)
        payload["candidate"] = {"binary": args.compare_plz, "results": candidate}

        print("\n=== Speedup Summary (Median) ===")
        print(f"{'Workload':34s} | {'Baseline (s)':>12s} | {'Optimized (s)':>13s} | {'Speedup':>9s} | {'Time Saved':>10s}")
        print("-" * 88)
        for k in primary:
            b = primary[k]["median_s"]
            c = candidate[k]["median_s"]
            speedup = b / c if c > 0 else float("inf")
            pct = (1.0 - c / b) * 100.0 if b > 0 else 0.0
            print(f"{k:34s} | {b:12.4f} | {c:13.4f} | {speedup:8.2f}x | {pct:+9.1f}%")

    if args.output:
        with open(args.output, "w") as out_f:
            json.dump(payload, out_f, indent=2)
            out_f.write("\n")
        print(f"\nSaved JSON results to {args.output}")


if __name__ == "__main__":
    main()
