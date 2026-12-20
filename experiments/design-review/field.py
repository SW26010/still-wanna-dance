"""Recalculate first-wave probe expectations and measured transfer costs."""
from itertools import permutations
import json
from math import ceil, isclose
from statistics import mean, median
from pathlib import Path

DATA = Path(__file__).resolve().parents[2] / "docs/evidence/design-review-20261220"


def first_wave(source, target, weighted):
    # Independent exponential priorities imply successive draws with
    # probability proportional to remaining weight. The common scale cancels.
    speed = [1/x if x else 0 for x in source]
    avg = mean(x for x in speed if x)
    weights = [1 + v / avg if weighted else 1 for v in speed]
    assert len(target) == len(weights) == 8
    # All failures were 30 s timeouts. In each possible initial group
    # one success predates the first possible exploring timeout.
    assert sorted(t for t in target if t)[len(target)-4] < 7500
    mass, wait = 0, 0
    for order in permutations(range(8), 4):
        remaining, probability = sum(weights), 1.
        for j in order:
            probability *= weights[j]/remaining
            remaining -= weights[j]
        mass += probability
        wait += probability*min(target[j] for j in order if target[j])
    assert isclose(mass, 1.)
    return wait


def late_by_slack(observations):
    # Block numbering restarts in each burst, including odd-sized bursts.
    return [[max(0, t - slack) if t else 30000
             for group in observations for t in group[offset::2]]
            for offset, slack in enumerate((0, 2000))]


if __name__ == "__main__":
    field = json.loads((DATA/"field.json").read_text())
    for panel in field["operations"]:
        source = panel["first"]
        target = "playback" if source == "catalog" else "catalog"
        print(source, "to", target, "weighted / uniform ms",
              *(round(first_wave(panel[source], panel[target], w), 2) for w in (True, False)))
    totals = {}
    for i, batch in enumerate(field["transfers"], 1):
        for arm in ("current", "EWMA", "load"):
            observations = [row["ms"] for row in batch["rows"] if row["arm"] == arm]
            assert len(observations) == 2
            times = [t for group in observations for t in group]
            urgent, ahead = late_by_slack(observations)
            cost = urgent + ahead
            print(i, arm, "full / attempts, mean and total late ms", sum(t>0 for t in times),
                  len(times), round(mean(cost), 2), sum(cost))
            full, now, later = totals.setdefault(arm, ([], [], []))
            full.extend(t for t in times if t > 0)
            now.extend(urgent)
            later.extend(ahead)
    for arm, (full, now, later) in totals.items():
        waits = now + later
        p95 = sorted(full)[ceil(.95 * len(full))-1]
        print(arm, "delivered / all, late ms, full p50/p95 ms",
              len(full), len(waits), round(mean(waits), 2), median(full), p95)
        print(arm, "0s and 2s slack (count, mean late ms)",
              [(len(group), round(mean(group), 2)) for group in (now, later)])
