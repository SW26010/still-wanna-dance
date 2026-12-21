"""Run tagged, isolated experiments. Report mean effects paired by whole scenario."""
import argparse
import collections
import json
import math
from pathlib import Path
import statistics as stats
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
OUTPUT = ROOT / "docs/evidence/design-review-20261220/trials.json"
SCORES = OUTPUT.with_name("scores.json")
SCORE_RUN = r"^TestScoreAblation$"
INDEPENDENT = OUTPUT.with_name("independent.json")
INDEPENDENT_RUN = r"^TestIndependentRoutes$"
TAGS = "-tags=no_easytier,swd_experiment"


def collect(pattern):
    p = subprocess.run(["node", "scripts/go-patches.mjs", "test", TAGS,
                        "./internal/cacheproxy", "./internal/upstreamstate", "./experiments/design-review/measure",
                        "-run", pattern, "-v", "-count=1", "-timeout=10m"],
                       cwd=ROOT, capture_output=True, encoding="utf8", errors="replace")
    scenes = collections.defaultdict(lambda: collections.defaultdict(dict))
    for line in p.stdout.splitlines():
        if "PAIR {" not in line:
            if p.returncode or line.startswith(("--- PASS", "ok\t")):
                print(line, file=sys.stderr)
            continue
        row = json.loads(line.partition("PAIR ")[2])
        group = scenes[row["Scene"]][row["Arm"]]
        if row["Seed"] in group:
            raise ValueError("duplicate pair")
        group[row["Seed"]] = row
    if p.returncode or not scenes:
        raise SystemExit(p.stderr[-2000:] or "trial failed or no observations")
    return scenes


def paired_delta(arm, reference, metric):
    diff = [v["Metrics"][metric] - reference[i]["Metrics"][metric] for i, v in arm.items()]
    avg = stats.mean(diff)
    width = 1.96 * stats.stdev(diff) / math.sqrt(len(diff))
    return [round(x, 4) for x in (avg, avg-width, avg+width)]


def summarize(scene):
    reference = scene["current"]
    result = {"n": len(reference)}
    for name, arm in sorted(scene.items()):
        if reference.keys() != arm.keys() or len(arm) < 2:
            raise ValueError("incomplete pairs")
        metrics = {}
        for metric in sorted(reference[min(reference)]["Metrics"]):
            vals = [v["Metrics"][metric] for v in arm.values()]
            metrics[metric] = round(stats.mean(vals), 4)
            if name != "current" and metric in ("wait", "fail", "waste", "unused"):
                metrics[metric + "_delta"] = paired_delta(arm, reference, metric)
            if "plain" in scene and metric in ("wait", "fail", "waste"):
                if name == "load0":
                    metrics[metric + "_vs_plain"] = paired_delta(arm, scene["plain"], metric)
                elif name == "load":
                    metrics[metric + "_vs_ewma"] = paired_delta(arm, scene["EWMA"], metric)
        if name == "ranked":
            metrics["wait_equal"] = sum(row["Metrics"]["wait"] == reference[i]["Metrics"]["wait"]
                                        for i, row in arm.items())
        complete = sorted(v for row in arm.values() for v in row["Delivered"] or [])
        if complete:
            metrics["complete_p50_p95"] = [round(complete[math.ceil(p*len(complete))-1], 3) for p in (.5, .95)]
        result[name] = metrics
    return result


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run", default=r"^TestPaired")
    parser.add_argument("--save", action="store_true", help="refresh aggregate evidence after review")
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    data = {name: summarize(scene) for name, scene in sorted(collect(args.run).items())}
    for name, row in data.items():
        print(name, row["n"], *(f'{arm}={v["wait"]}' for arm,v in row.items() if arm != "n"))
    output = {SCORE_RUN: SCORES, INDEPENDENT_RUN: INDEPENDENT}.get(args.run, OUTPUT)
    if args.run == INDEPENDENT_RUN:
        original = json.loads(OUTPUT.read_bytes())
        scores = json.loads(SCORES.read_bytes())
        for scene, alias in [("stable", "independent"), ("large", "large-independent"), ("stale", "stale-independent")]:
            control = {**original["route/" + alias], **scores["route/" + alias]}
            row = data["independent/" + scene]
            for arm in ("current", "load0", "maximum", "single-price", "load", "EWMA"):
                if row["n"] != control["n"] or any(row[arm][k] != v for k, v in control[arm].items()):
                    raise SystemExit("Independent controls differ for " + scene + " " + arm)
        expected = {"n", "current", "plain", "load0", "EWMA", "load", "near", "no-active", "single-price", "maximum"}
        if len(data) != 17 or any(set(row) != expected for row in data.values()):
            raise SystemExit("Incomplete independent comparison")
    if args.run == SCORE_RUN:
        original = json.loads(OUTPUT.read_text())
        # TestPairedSharing's separate grid is outside runRouteScenes.
        routes = {name for name in original if name.startswith("route/") and not name.startswith("route/grid-")}
        if data.keys() != routes or any(
            row["n"] != original[name]["n"] or row["current"] != original[name]["current"]
            for name, row in data.items()
        ):
            raise SystemExit("Score ablation did not reproduce the original route controls")
    if args.check:
        previous = json.loads(output.read_text())
        changed = [k for k in data if data[k] != previous.get(k)]
        if changed or (args.run in ("^TestPaired", SCORE_RUN, INDEPENDENT_RUN) and data.keys() != previous.keys()):
            raise SystemExit("Paired evidence differs in " + ", ".join(changed))
    if args.save:
        if output == OUTPUT and (args.run != "^TestPaired" or
                                 {k.partition("/")[0] for k in data} != {"route","probe","race","queue"}):
            raise SystemExit("Refusing partial output")
        output.write_text(json.dumps(data, ensure_ascii=True, indent=2) + "\n", encoding="ascii", newline="\n")
