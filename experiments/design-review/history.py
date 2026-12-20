"""Day-to-day stability of full-block measurements. Output contains no route IDs."""
import argparse
from collections import defaultdict
from datetime import date, timedelta
import json
from math import ceil
from pathlib import Path
import re
import statistics
import sys

from overlap import FIELD, seconds

DATA = Path(__file__).resolve().parents[2] / "docs/evidence/design-review-20261220"


def observations(root, month, downloads_only=False, through=None):
    days = defaultdict(lambda: defaultdict(list))
    for f in sorted(root.glob(month.replace("-", "") + "*.log*")):
        if not re.search(r"\.log(?:\.\d+)?$", f.name):
            continue
        with f.open("rb") as lines:
            for line in lines:
                if b" event_name=resource_route_attempt " not in line:
                    continue
                row = dict(FIELD.findall(line.decode("utf8", "replace")))
                if downloads_only and row["source"] != "download":
                    continue
                if (row["source"] not in ("sample", "download") or row.get("ip", '""') == '""'
                        or row["network_failure"] != "false" or row["bytes"] != "1048576"):
                    continue
                stamp = line.split(maxsplit=1)[0]
                if stamp.startswith(month.encode()) and (through is None or stamp[:10] <= through.isoformat().encode()):
                    days[date.fromisoformat(stamp[:10].decode())][row["host"], row["ip"]].append(
                        (stamp, seconds(row["duration"])))
    return days


def ewma(series):
    avg = None
    for _, duration in sorted(series):
        avg = duration if avg is None else (avg + duration) / 2
    return avg


def compare(days):
    scores = {day: {k: ewma(s) for k, s in data.items()} for day, data in days.items()}
    result = []
    for day, left in sorted(scores.items()):
        right = scores.get(day + timedelta(days=1), {})
        both = sorted(left.keys() & right.keys())
        if len(both) < 10:
            continue
        a, b = sorted(left, key=left.get), sorted(right, key=right.get)
        corr = statistics.correlation([left[k] for k in both], [right[k] for k in both], method="ranked")
        result.append(dict(day=day.day, routes=[len(a), len(b)], common=len(both),
                           spearman=round(corr, 4), observed=len(set(a[:10]) & set(b)),
                           retained=len(set(a[:10]) & set(b[:10])),
                           leader_rank=b.index(a[0])+1 if a[0] in right else None))
    if not result:
        raise ValueError("no consecutive days with ten or more common routes")
    last = days[max(days)]
    fastest, second = sorted(last, key=lambda k: ewma(last[k]))[:2]
    latest = [int(1000 * max(s)[1]) for s in last.values()]
    recent = int(1000 * max(last[fastest])[1])
    return dict(pairs=result, last_day=dict(paths=len(last), successes=sum(map(len, last.values())),
                repeated=sum(len(s)>1 for s in last.values()), fastest_ms=round(1000*ewma(last[fastest]), 3),
                second_ms=round(1000*ewma(last[second]), 3), recent_ms=recent,
                matching_recent=latest.count(recent), fastest_samples=len(last[fastest])))


def transfer_cost(row):
    # Each entry is one block with its optional second attempt.
    for slot, attempts in enumerate(row["MS"]):
        if len(attempts) not in (1, 2) or any(ms >= 0 for ms in attempts[:-1]):
            raise ValueError("invalid retry")
        slack = ((slot + row["Round"]) % 2)*2000
        elapsed = sum(map(abs, attempts))
        cost = min(30000, max(0, elapsed-slack)) if attempts[-1] > 0 else 30000
        yield cost, slack, elapsed, len(attempts)-1, int(attempts[-1] <= 0)


def source_effect(data, slack):
    a = [r for r in data["nextDownloads"] if r["slack"] == slack]
    b = [r for r in data["nextMixed"] if r["slack"] == slack]
    if [(r["day"], r["paths"]) for r in a] != [(r["day"], r["paths"]) for r in b]:
        raise ValueError("Inconsistent business outcomes or event dates")
    delta = [round(x["cost"][0] - y["cost"][0], 1) for x, y in zip(a, b)]
    extreme = max(range(len(a)), key=lambda i: abs(delta[i]))
    print("Download-only vs mixed prior, same business candidates, slack", slack,
          "ms (current / EWMA / greedy)", [[round(statistics.mean(col), 2)
          for col in zip(*(r["cost"] for r in group))] for group in (a, b)])
    print("Current delta ms, ties, largest absolute change (day, ms), mean excluding it",
          round(statistics.mean(delta), 2), delta.count(0), a[extreme]["day"], delta[extreme],
          round(statistics.mean(delta[:extreme] + delta[extreme+1:]), 2))


def report(data):
    for source in ("daily", "downloadsOnly"):
        pairs = data[source]["pairs"]
        print(source, "last day", data[source]["last_day"])
        print(source, "adjacent days, leader retained, top ten observed/retained, median rank correlation",
              len(pairs), sum(p["leader_rank"] == 1 for p in pairs),
              sum(p["observed"] for p in pairs), sum(p["retained"] for p in pairs),
              statistics.median(p["spearman"] for p in pairs))
    for slack in (0, 2):
        source_effect(data, slack)
        rows = [r["cost"] for r in data["next"] if r["slack"] == slack]
        print("day ahead, slack", slack, "mean ms (current / EWMA / greedy)",
              [round(statistics.mean(x), 2) for x in zip(*rows)],
              "days current lower than each alternative",
              [sum(x[0]<x[i] for x in rows) for i in (1, 2)])
    batches = data["transfers"]
    for arm in ("current", "load"):
        groups = [r for r in batches if r["Arm"] == arm]
        results = [rec for row in groups for rec in transfer_cost(row)]
        full = sorted(x[2] for x in results if not x[4])
        print(arm, "round means", [statistics.mean(x[0] for x in transfer_cost(r)) for r in groups])
        print(arm, "blocks, retries, failed, mean late ms, by slack, full p95 ms", len(results),
              sum(x[3] for x in results), sum(x[4] for x in results),
              statistics.mean(x[0] for x in results),
              [statistics.mean(x[0] for x in results if x[1] == s) for s in (0, 2000)],
              full[ceil(.95*len(full))-1] if full else None)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path)
    parser.add_argument("--month", default="2026-12", help="YYYY-MM")
    parser.add_argument("--through", type=date.fromisoformat, help="last included observation date (YYYY-MM-DD)")
    parser.add_argument("--downloads-only", action="store_true", help="omit all independent samples")
    parser.add_argument("--check", action="store_true", help="check TestNextDayFirst output on stdin")
    args = parser.parse_args()
    if args.logs:
        print(json.dumps(compare(observations(args.logs, args.month, args.downloads_only, args.through)), indent=2))
    else:
        data = json.loads((DATA/"history.json").read_text())
        if args.check:
            names = {"NEXT": "next", "DOWNLOAD": "nextDownloads", "MIXED": "nextMixed"}
            groups = defaultdict(list)
            for line in sys.stdin:
                if match := re.search(r" (NEXT|DOWNLOAD|MIXED) (\{.*\})", line):
                    groups[names[match[1]]].append(json.loads(match[2]))
            for key in names.values():
                if groups[key] != data[key]:
                    raise SystemExit("Next-day evidence differs or missing for " + key)
            print("All three next-day comparisons matched.")
        report(data)
