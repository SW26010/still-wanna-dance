"""Compare fixed-IP batch throughput, contiguous prefixes and same-IP block costs."""
import argparse
from collections import defaultdict
import json
from pathlib import Path
from statistics import mean, median
from typing import NamedTuple

from history import DATA
from overlap import read_attempts

OUTPUT = DATA / "ip-concurrency.json"
MIB = 1 << 20


def study(kind):
    return json.loads((DATA.parent / f"cf-{kind}-20261014" / "summary.json").read_bytes())


def throughput_pairs():
    """Pair by IP and round within each published run, never across runs."""
    low = study("concurrency")["rounds"]
    sweep = study("multi-ip")["arms"]
    high = study("high-concurrency")["arms"]

    def speeds(arms, a, b):
        return zip(arms[a]["mibPerSec"]["values"], arms[b]["mibPerSec"]["values"], strict=True)

    yield "30 MiB 1->4", [(r["arms"]["range-1"]["mibPerSec"], r["arms"]["range-4"]["mibPerSec"])
                          for r in low]
    yield "30 MiB 4->12", [p for ip in ("ip1", "ip2", "ip3") for p in speeds(sweep, f"{ip}-4", f"{ip}-12")]
    yield "30 MiB long->12", list(speeds(sweep, "long-ip1", "ip1-12"))
    for a, b in ((8, 16), (12, 16), (8, 32)):
        yield f"96 MiB {a}->{b}", list(speeds(high, f"ip1-{a}", f"ip1-{b}"))


def prefix_ms(arm, count):
    # transfers() already checks every offset, size and hash. A later block
    # cannot close a gap in the first count MiB, even if it finishes first.
    return max(r["startMS"] + r["elapsedMS"] for r in arm["requests"] if r["offset"] < count * MIB)


class Transfer(NamedTuple):
    ip: str
    elapsed: float
    body: float
    reused: bool
    active: float
    reading: float


def overlap_count(interval, spans):
    # Mean number of simultaneous requests on this IP during this interval, including itself.
    start, end = interval
    return sum(max(0, min(end, b) - max(start, a)) for a, b in spans) / (end - start)


def transfers(arm, width, ips, hashes, speed):
    if (not arm["ok"] or arm["peakRequests"] != width or arm["concurrency"] != width
            or abs(arm["mibPerSec"] - speed) > 1e-6):
        raise ValueError("Group differs from published result")
    requests = sorted(arm["requests"], key=lambda r: r["offset"])
    if len(requests) != len(hashes):
        raise ValueError("Missing blocks")
    spans, bodies = defaultdict(list), defaultdict(list)
    rows = []
    for i, r in enumerate(requests):
        ip = r["remote"].split(":")[0]
        start, end = r["startMS"], r["startMS"] + r["elapsedMS"]
        first = start + r["firstBodyMS"]
        if (r["status"] != 206 or r["offset"] != i * MIB or r["length"] != MIB
                or r["bytes"] != MIB or r["hashes"] != [hashes[i]]
                or ip not in ips or not start < first < end):
            raise ValueError("Invalid block comparison")
        spans[ip].append((start, end))
        bodies[ip].append((first, end))
        rows.append((ip, r, (start, end), (first, end)))
    if set(spans) != set(ips):
        raise ValueError("Missing path in group")
    return [Transfer(ip, r["elapsedMS"], r["elapsedMS"] - r["firstBodyMS"], r["reused"],
                     overlap_count(interval, spans[ip]), overlap_count(body, bodies[ip]))
            for ip, r, interval, body in rows]


def compare_rounds(rounds):
    # Each pair must refer to the same round, origin, IP, offset, size and validated bytes.
    pairs = [pair for batch in rounds for pair in batch]
    if not pairs or any(a.ip != b.ip for a, b in pairs):
        raise ValueError("Mismatched path")
    reused = [(a, b) for a, b in pairs if a.reused and b.reused]

    def ratios(group):
        return [round(median(a.elapsed / b.elapsed for a, b in group), 4),
                round(median(a.body / b.body for a, b in group), 4)]

    def elapsed_ms(side):
        times = sorted(p[side].elapsed for p in pairs)
        return [round(median(times), 1), round(times[(95 * len(times) - 1) // 100], 1)]

    return dict(n=len(pairs), median=ratios(pairs), byRound=[ratios(batch) for batch in rounds],
                elapsedMS=[elapsed_ms(0), elapsed_ms(1)],
                bothReused=len(reused), reusedMedian=ratios(reused) if reused else [],
                active=[round(median(p[i].active for p in pairs), 3) for i in (0, 1)],
                reading=[round(median(p[i].reading for p in pairs), 3) for i in (0, 1)])


def extract_ranges(root):
    # Use the published round list, including the replacement round and the slow single stream.
    fixed, single, high = defaultdict(list), defaultdict(list), defaultdict(list)
    prefixes = defaultdict(list)
    records = study("concurrency")
    runs = {}
    for row in records["rounds"]:
        file, number = row["key"].split(":")
        if file not in runs:
            runs[file] = json.loads((root / (file + ".json")).read_bytes())
        raw = runs[file]
        hashes = raw["runs"][0]["requests"][0]["hashes"]
        if raw["ip"] != records["ip"] or raw["host"] != records["host"] or len(hashes) != 30:
            raise ValueError("Fixed path differs")
        arms = {r["arm"]: r for r in raw["runs"] if r["round"] == int(number)}
        for width in (1, 2, 3, 4):
            key = f"range-{width}"
            rows = transfers(arms[key], width, [raw["ip"]], hashes, row["arms"][key]["mibPerSec"])
            if width == 1:
                baseline = rows
            else:
                fixed[width].append(list(zip(rows, baseline)))

    for file, study_name, comparisons in (("sweep-01", "multi-ip", [(4, 12)]),
                                           ("high-01", "high-concurrency", [(8, 16), (8, 32)])):
        raw = json.loads((root / (file + ".json")).read_bytes())
        summary = study(study_name)
        ips = summary["ips"]
        hashes = raw["runs"][0]["requests"][0]["hashes"]
        if raw["ips"] != ips or len(hashes) * MIB != summary["intervalBytes"]:
            raise ValueError("Path list or length differs")
        for number in range(1, summary["rounds"] + 1):
            arms = {r["arm"]: r for r in raw["runs"] if r["round"] == number}

            def blocks(label, width, targets):
                key = f"{label}-{width}"
                speed = summary["arms"][key]["mibPerSec"]["values"][number - 1]
                return transfers(arms[key], width, targets, hashes, speed)

            if study_name == "multi-ip":
                for width in (4, 6, 8, 12):
                    singles = {ip: blocks(f"ip{i}", width, [ip]) for i, ip in enumerate(ips, 1)}
                    mixed = blocks("multi", width, ips)
                    single[width].append([(singles[r.ip][i], r) for i, r in enumerate(mixed)])
            else:
                baseline = blocks("ip1", 8, ips)
                for width in (12, 16, 24, 32):
                    high[width].append(list(zip(blocks("ip1", width, ips), baseline)))
            for i in range(1, len(ips) + 1):
                for a, b in comparisons:
                    prefixes[a, b].append((prefix_ms(arms[f"ip{i}-{a}"], 16),
                                           prefix_ms(arms[f"ip{i}-{b}"], 16)))

    ranges = {key: {str(n): compare_rounds(rounds) for n, rounds in groups.items()}
              for key, groups in (("vsOne", fixed), ("singleVsThree", single), ("vsEight", high))}
    return ranges, prefixes


class Forecast(NamedTuple):
    ip: str
    peers: int
    age: float
    overlap: float
    elapsed: float
    prior: float
    solo: float | None


def snapshots(ordered):
    """Current view before each dispatch. Consume the maps before advancing the iterator."""
    completed = sorted(ordered, key=lambda r: (r[1], r[0]))
    prior, stamp, solo = {}, {}, {}
    active, overlap = [], set()
    pos = 0
    for start, end, ip, *_ in ordered:
        while pos < len(completed) and completed[pos][1] < start:
            init, finish, key, failed, full, seconds = completed[pos]
            if full and not failed:
                prior[key] = (prior.get(key, seconds) + seconds) / 2
                stamp[key] = finish
                if (init, key) not in overlap:
                    solo[key] = (solo.get(key, seconds) + seconds) / 2
            pos += 1
        active = [(a, b, k) for a, b, k in active if b > start]
        peers = defaultdict(list)
        for a, b, k in active:
            if a < start:
                peers[k].append(b)
            if k == ip:
                overlap.update(((a, k), (start, ip)))
        active.append((start, end, ip))
        yield prior, stamp, solo, peers


def forecasts(ordered, counts):
    for row, (prior, stamp, solo, peers) in zip(ordered, snapshots(ordered)):
        start, end, ip, failed, full, duration = row
        other = peers[ip]
        if not other:
            continue
        counts["busy"] += 1
        if ip not in prior:
            counts["noPrior"] += 1
        elif failed:
            counts["failed"] += 1
        elif not full:
            counts["partial"] += 1
        else:
            overlap = min(1., (max(other) - start) / duration)
            yield Forecast(ip, len(other), start - stamp[ip], overlap, duration, prior[ip], solo.get(ip))


def errors(rows):
    if not rows:
        return dict(n=0)
    simple = [abs(r.elapsed - r.prior) for r in rows]
    scaled = [abs(r.elapsed - r.prior * (1+r.peers)) for r in rows]
    return dict(n=len(rows), ratio=round(median(r.elapsed / r.prior for r in rows), 4),
                plainMAE=round(1000*mean(simple), 2), scaledMAE=round(1000*mean(scaled), 2),
                plainMedian=round(1000*median(simple), 2), scaledMedian=round(1000*median(scaled), 2),
                closer=sum(a < b for a, b in zip(simple, scaled)))


def paired_choices(ordered, gap):
    # Match on information available before the first start, score outcomes afterwards.
    used = set()
    for i, (a, (prior, _, _, peers)) in enumerate(zip(ordered, snapshots(ordered))):
        ip = a[2]
        if i in used or ip not in prior:
            continue
        for j in range(i + 1, len(ordered)):
            b = ordered[j]
            if b[0] - a[0] > gap:
                break
            other = b[2]
            if j in used or other not in prior or len(peers[ip]) == len(peers[other]):
                continue
            used.add(j)
            simple = prior[ip] > prior[other]
            scaled = prior[ip] * (1 + len(peers[ip])) > prior[other] * (1 + len(peers[other]))
            yield (a, b)[simple], (a, b)[scaled], simple != scaled
            break


def paired_summary(group):
    changed = [(a, b) for a, b, diff in group if diff]
    scored = [(a, b) for a, b in changed if (a[3] or a[4]) and (b[3] or b[4])]
    clean = [(a, b) for a, b in scored if not (a[3] or b[3])]

    def cost(a):
        return 30 if a[3] else min(a[5], 30)

    return dict(pairs=len(group), changed=len(changed), scored=len(scored), full=len(clean),
                plainFaster=sum(a[5] < b[5] for a, b in clean),
                scaledFaster=sum(a[5] > b[5] for a, b in clean),
                failures=[sum(row[k][3] for row in scored) for k in (0, 1)],
                trialMs=[round(1000 * mean(cost(v[k]) for v in scored), 2) for k in (0, 1)] if scored else [])


def extract_logs(root):
    by_session, _ = read_attempts(root, through=b"2026-12-19")
    counts = dict(attempts=sum(map(len, by_session.values())), busy=0, noPrior=0, failed=0, partial=0)
    paths = defaultdict(list)
    for (_, host), requests in by_session.items():
        requests.sort(key=lambda r: (r[0], r[2]))
        for r in forecasts(requests, counts):
            paths[host, r.ip].append(r)
    if not paths:
        raise ValueError("Missing full-block observations")
    ordered = sorted(paths.values(), key=len, reverse=True)
    rows = [r for path in ordered for r in path]
    comparisons = {str(ms): paired_summary([p for group in by_session.values()
                                             for p in paired_choices(group, ms / 1000)])
                   for ms in (100, 250, 1000, 2000)}
    return dict(counts=counts, paths=len(paths), largestPath=len(ordered[0]), all=errors(rows),
                comparisons=comparisons,
                soloHistory=errors([r._replace(prior=r.solo) for r in rows if r.solo is not None]),
                one=errors([r for r in rows if r.peers == 1]),
                several=errors([r for r in rows if r.peers >= 2]),
                recent=errors([r for r in rows if r.age <= 60]),
                sustained=errors([r for r in rows if r.overlap >= .75]),
                excludingLargest=errors([r for path in ordered[1:] for r in path]))


def report(data, prefixes):
    for label, pairs in throughput_pairs():
        before, after = zip(*pairs)
        gains = [100 * (b / a - 1) for a, b in pairs]
        print(label, f"{median(before):.2f} -> {median(after):.2f} MiB/s",
              f"paired {median(gains):+.1f}% ({min(gains):+.1f}% to {max(gains):+.1f}%)",
              f"faster {sum(g > 0 for g in gains)}/{len(pairs)}")
    for (a, b), pairs in prefixes.items():
        before, after = zip(*pairs)
        saved = [x - y for x, y in pairs]
        print(f"First 16 MiB {a}->{b}: {median(before):.0f} -> {median(after):.0f} ms",
              f"paired saving {median(saved):.0f} ms, faster {sum(d > 0 for d in saved)}/{len(pairs)}")
    print("Fixed path, median duration ratios [whole, after first body byte]")
    for label, groups in data["ranges"].items():
        for width, row in groups.items():
            print(label, width, row)
    groups = study("multi-ip")["arms"]
    for n in (4, 6, 8, 12):
        values = [groups[f"{k}-{n}"]["mibPerSec"]["values"] for k in ("ip1", "ip2", "ip3", "multi")]
        gain = [100*(row[-1]/median(row[:3])-1) for row in zip(*values)]
        print(n, "multi vs same-round median single IP, percent", [round(x, 2) for x in gain],
              "median", round(median(gain), 2))
    for label, row in data["history"].items():
        print(label, row)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, help="private SWD debug log directory")
    parser.add_argument("--ranges", type=Path, help="original fixed-IP archive directory")
    args = parser.parse_args()
    data = json.loads(OUTPUT.read_bytes())
    if args.logs and extract_logs(args.logs) != data["history"]:
        raise SystemExit("Log aggregates differ")
    prefixes = {}
    if args.ranges:
        ranges, prefixes = extract_ranges(args.ranges)
        if ranges != data["ranges"]:
            raise SystemExit("Fixed-IP measurements differ")
    report(data, prefixes)
