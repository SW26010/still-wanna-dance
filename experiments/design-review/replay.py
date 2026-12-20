"""Offline replay and comparison against independently recorded trial summaries."""
import hashlib
import json
from math import ceil
from pathlib import Path
from random import Random
from statistics import mean, median

from model import H, Router

DATA = Path(__file__).resolve().parents[2] / "docs/evidence/design-review-20261220"
FIELDS = ("wait_s", "payload_mib", "waste_mib", "attempts", "terminal_fail")
VARIANTS = ("baseline", "default", "no-exploration", "temperature025", "adaptive")
RUNS = 1024


def read(name):
    return json.loads((DATA / (name + ".json")).read_text(encoding="utf8"))


def request(router, row, order, start):
    now, need = start, start + 2
    waste = 0
    for attempt in (1, 2):
        now = max(now, min(router.until[i] for i in order))
        ready = [i for i in order if router.until[i] <= now]
        route = router.choose(ready, now, need - now, attempt == 1)
        order.remove(route)
        seconds, discarded = row[route]
        # The archived simulator added seconds to a binary64 epoch clock.
        # Preserve its 2^-22 s resolution after removing absolute timestamps.
        now += round(seconds * 2**22) / 2**22
        if now > need + H:
            raise ValueError("partial transfer outside observation window")
        router.observe(route, now, seconds, discarded)
        if discarded == -1:
            return max(0, now - need), 1 + waste, waste, attempt, 0
        waste += discarded / 2**20
    return H, waste, waste, 2, 1


def replay(panel, variant):
    warm, *rows = panel["cells"]
    ends = panel["calibrationEnd"]
    totals = [0.] * len(FIELDS)
    for seed in range(1, RUNS + 1):
        router = Router(variant, seed)
        for i in sorted(range(len(warm)), key=ends.__getitem__):
            router.observe(i, ends[i], *warm[i])
        for j, (row, start) in enumerate(zip(rows, panel["dispatch"], strict=True)):
            order = list(range(len(warm)))
            Random(seed * 100003 + j * 1009 + 1867).shuffle(order)
            result = request(router, row, order, start)
            for k, value in enumerate(result):
                totals[k] += value
    return {key: round(x / (RUNS * len(rows)), 5) for key, x in zip(FIELDS, totals)}


def first_attempt(rounds, power=1, require_success=True):
    """Two routes, both measured every round. The first round only calibrates."""
    times, successes = [], []
    for j, current in enumerate(rounds[1:], 1):
        weights = []
        for history in zip(*rounds[:j]):
            valid = sum(x is not None for x in history)
            cost = sum(30 if x is None else x for x in history)
            eligible = valid and (not require_success or history[-1] is not None)
            weights.append((valid / cost) ** power if eligible else 0)
        times.append(sum(w * (30 if x is None else x) for w, x in zip(weights, current)) / sum(weights))
        successes.append(sum(w for w, x in zip(weights, current) if x is not None) / sum(weights))
    return mean(times), mean(successes)


def summaries():
    for op, rounds in read("metadata").items():
        for power, gate in ((1, True), (1, False), (0, True), (2, True)):
            seconds, ok = first_attempt(rounds, power, gate)
            print(op, "power", power, "require success", gate, round(seconds, 4), round(ok, 5))
    for key, row in read("temperature").items():
        panel, arm = key.split("/")
        if panel != "frozen":
            metrics = row["metrics"]
            print(key, "delta ms", round(1000 * (metrics[arm]["wait_s"] - metrics["current"]["wait_s"]), 2))
    race = read("race")
    for key, row in race["simulation"].items():
        for baseline in ("keep", "silence", "current"):
            a, b = row["arms"]["all"], row["arms"][baseline]
            print(key, "immediate vs", baseline, "(reader ms, peer ms, waste KiB)",
                  round(1000 * (a["u"] - b["u"])), round(1000 * (a["b"] - b["b"])),
                  round(1024 * (a["w"] - b["w"])))
    for name, arm in race["traces"]["arms"].items():
        print(name, "wait ms, waste KiB", round(arm["wait_s"] * 1000), round(arm["waste_kib"]))
    gateway = read("gateway")
    for status in ("200", "206"):
        results = {k: n for k, n in gateway["get"].items() if k.startswith(status + "_")}
        print(status, "GETs", sum(results.values()), results)
    for origin, gaps in gateway["gaps"].items():
        print(origin, "departures", sum(gaps.values()), "cumulative opportunities", {
            limit: sum(n for k, n in gaps.items() if k.startswith("to_") and float(k[3:-1]) <= limit)
            for limit in (0.1, 0.5, 1, 2, 5, 10, 30)})
    waste = sum(n for k, n in gateway["races"].items() if k.endswith("_waste_bytes"))
    print("Race waste MiB", round(waste / 2**20, 3))
    active = gateway["active_before_race"]
    print("Race starts, services, recent schedule, 16 active blocks",
          gateway["totals"]["block_race_started"], gateway["race_services"],
          sum(active.values()), active["16"])
    versions = read("queue")
    for version, q in versions.items():
        print(version, "room selections at head / all", q["AtHead"], q["Selections"])
    q = versions["extended"]
    w = read("window")["counts"]
    if (q["Files"], q["QueueFiles"], q["Snapshots"]) != (w["files"], w["queueFiles"], w["snapshots"]):
        raise SystemExit("Queue parser and window study use different input counts")
    print("Retry to start (s)", sorted((int(k), n) for k, n in q["RetryStart"].items()))


def main():
    for file in read("manifest")["files"]:
        contents = (DATA / file["name"]).read_bytes().replace(b"\r\n", b"\n")
        if len(contents) != file["bytes"] or hashlib.sha256(contents).hexdigest() != file["sha256"]:
            raise SystemExit("Data mismatch: " + file["name"])
    summaries()
    print("Field: mean / P95 / late mean (ms), late count")
    for trial, columns in read("delivery-us").items():
        for arm, us in columns.items():
            late = [max(0, x - 2_000_000) for x in us]
            p95 = sorted(us)[ceil(.95 * len(us)) - 1]
            print(trial, arm, round(mean(us) / 1000, 3), p95 / 1000,
                  round(mean(late) / 1000, 3), sum(x > 0 for x in late))
    print("Dispatch median (ns)", {k: median(v) for k, v in read("dispatch-ns").items()})
    print("Replay:", *FIELDS)
    actual = {}
    for name, panel in read("panels").items():
        actual[name] = {}
        for variant in VARIANTS:
            result = replay(panel, variant)
            print(name, variant, *result.values(), flush=True)
            actual[name][variant] = result
    if actual != read("expected"):
        raise SystemExit("Mismatch with historical five-decimal means")
    print("Historical replay matched.")


if __name__ == "__main__":
    main()
