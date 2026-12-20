"""Exact first-choice expectations conditional on the measured routes of each block."""
import argparse
import json
from pathlib import Path
from statistics import mean
import sys

DATA = Path(__file__).resolve().parents[2] / "docs/evidence/design-review-20261220"
ARMS = ("current", "minimum_loss", "ewma", "near_ewma", "uniform", "single_price")


def extract(lines):
    groups = {}
    for line in lines:
        if " BATCH " in line:
            name = line.split(" BATCH ")[1].strip()
            batch = groups.setdefault(name, dict(single=0, blocks=[]))
        elif " COLD " in line:
            batch["blocks"].append(json.loads(line.split(" COLD ")[1]))
        elif line.rstrip().endswith(" SINGLE"):
            batch["single"] += 1
    for b in groups.values():
        b["blocks"].sort()
    return groups


def evaluate(row, slack):
    greedy, minimum, covered, mass, near, cells = row
    k = slack // 2000
    n = len(cells)
    if n not in (2, 3) or slack not in (0, 2000) or not (0 <= greedy < n and 0 <= minimum[k] < n):
        raise ValueError("invalid decision")
    if greedy not in near or len(set(near)) != len(near) or not all(0 <= i < n for i in near):
        raise ValueError("invalid near set")
    weights = [x[4+k] for x in cells]
    single = [x[6+k] for x in cells]
    if any(abs(sum(w)-1_000_000) > 1 or min(w) < 0 for w in (weights, single)):
        raise ValueError("invalid probabilities")
    result = []
    for i, (_, ms, waste, retry, *_) in enumerate(cells):
        failed = ms < 0
        if failed and not (0 <= retry < n and cells[retry][1] > 0 and 0 <= waste <= 2**20):
            raise ValueError("no observed successful alternate")
        if not failed and (retry != -1 or waste or ms == 0):
            raise ValueError("invalid success")
        elapsed = abs(ms) + (cells[retry][1] if failed else 0)
        result.append((min(30000, max(0, elapsed-slack)), elapsed, 100*failed, waste/1024))

    def expected(p, values):
        return sum(w*x for w, x in zip(p, values))/sum(p)

    return [[expected(weights, v), v[minimum[k]], v[greedy], mean(v[i] for i in near),
             mean(v), expected(single, v)] for v in zip(*result)]


def stats(rows, slack):
    return [[round(mean(column), 3) for column in zip(*metric)]
            for metric in zip(*(evaluate(r, slack) for r in rows))]


def report(data):
    rows = [r for group in data.values() for r in group["blocks"]]
    partial = [r for r in rows if any(x[1] < 0 for x in r[-1])]
    clean = [r for r in rows if all(x[1] > 0 for x in r[-1])]
    print("Single / comparable / full / partial", sum(d["single"] for d in data.values()),
          len(rows), len(clean), len(partial))
    print("Two / three measured routes, total transfers", sum(len(r[-1])==2 for r in rows),
          sum(len(r[-1])==3 for r in rows), sum(len(r[-1]) for r in rows))
    print("Full pool covered: EWMA blocks, current probability % (zero/two seconds)",
          sum(r[2] for r in rows), [round(mean(r[3][k] for r in rows)/1e4, 3) for k in (0, 1)])
    print("Columns:", *ARMS)
    for slack in (0, 2000):
        print("Slack ms", slack)
        for label, group in (("all", rows), ("complete", clean), ("partial", partial)):
            late, elapsed, failed, waste = stats(group, slack)
            print(label, "mean late ms", late, "uncapped elapsed ms", elapsed,
                  "retry %", failed, "discarded KiB", waste)
        for label, group in data.items():
            print(label, len(group["blocks"]), stats(group["blocks"], slack)[0])

        def gain(row):
            late = evaluate(row, slack)[0]
            return late[2]-late[0]

        largest = max(partial, key=gain)
        remaining = [r for r in rows if r is not largest]
        print("Omit timeout with largest EWMA - current difference",
              f"({len(remaining)}/{len(rows)} comparable blocks), mean late ms", stats(remaining, slack)[0])
        print("Batch-weighted mean ms", [round(mean(v), 1) for v in zip(
            *(stats(b["blocks"], slack)[0] for b in data.values()))])
        for label, pool, groups in (
            (f"batch ({len(data)-1}/{len(data)} batches)", rows, [b["blocks"] for b in data.values()]),
            (f"timeout ({len(partial)-1}/{len(partial)} timeout blocks)", partial, [[r] for r in partial]),
        ):
            diffs = []
            for removed in groups:
                held = {id(r) for r in removed}
                diffs.append(mean(gain(r) for r in pool if id(r) not in held))
            print("EWMA - current, omit one", label, "ms", round(min(diffs), 2), round(max(diffs), 2))
        for row in partial:
            print("Timed out with EWMA ms", next(x[0] for x in row[-1] if x[1]<0),
                  "average late ms", stats([row], slack)[0])


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--check", action="store_true", help="verify local Go extraction on stdin")
    args = parser.parse_args()
    data = json.loads((DATA/"cold.json").read_bytes())
    if args.check:
        actual = extract(sys.stdin)
        if not actual:
            raise SystemExit("No batches on stdin. Check the Go test output and SWD_COLD_ARCHIVE.")
        if actual != data:
            raise SystemExit("Local measurements differ from cold.json")
        print("Local measurements matched.")
    report(data)
