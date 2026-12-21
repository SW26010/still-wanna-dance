"""Estimate prefetch readiness from queue history. Export aggregate counts only."""
import argparse
from bisect import bisect_left, bisect_right
from collections import Counter, defaultdict
from contextlib import closing
from datetime import datetime
import json
from math import floor
from pathlib import Path
import re
import sqlite3
from typing import NamedTuple

OUTPUT = Path(__file__).resolve().parents[2] / "docs/evidence/design-review-20261220/window.json"
MIB = 2**20
SONG = re.compile(rb'"songId":\s*(-?\d+)')
PLAY = re.compile(rb"/Songs/play\?id=(\d+)", re.I)


class Departure(NamedTuple):
    at: int
    song: int
    queued: int
    start: int
    index: int


def library(path):
    query = "SELECT id, end, byte_size FROM songs LEFT JOIN song_media ON id=song_id LEFT JOIN media USING(md5)"
    duration, size = {}, {}
    with closing(sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True)) as db:
        for song, end, length in db.execute(query):
            if end and end > 0:
                duration[song] = end
            if length and length > 0:
                size[song] = length / MIB
    return duration, size


def rooms(path, counts):
    events = []
    seen = False
    with path.open("rb") as lines:
        for line in lines:
            if (b"[Behaviour] OnLeftRoom" in line or b"[Behaviour] Entering Room:" in line
                    or b"[Behaviour] Joining wrld_" in line):
                if events:
                    yield events
                events = []
                continue
            if b"[VideoQueueManager]" in line and (
                    b"syncedQueuedInfoJson =" in line or b"queue info serialized:" in line):
                kind, value = "queue", tuple(map(int, SONG.findall(line)))
                counts["snapshots"] += 1
                if not seen:
                    counts["queueFiles"] += 1
                    seen = True
            elif b"USharpVideo (WannaDance)" in line and b"Started video:" in line and (m := PLAY.search(line)):
                kind, value = "start", int(m[1])
            else:
                continue
            dt = datetime.strptime(line[:19].decode("ascii"), "%Y.%m.%d %H:%M:%S")
            t = int((dt - datetime(1970, 1, 1)).total_seconds())
            if events and t < events[-1][0]:
                raise ValueError("Out-of-order events within a room")
            events.append((t, kind, value))
    if events:
        yield events


def match(events, counts):
    starts = defaultdict(list)
    for t, kind, v in events:
        if kind == "start":
            starts[v].append(t)
    previous, pending, history, plays = (), {}, [], []
    for t, kind, queue in events:
        if kind != "queue" or queue == previous:
            continue
        history.append((t, queue))
        for song in dict.fromkeys(previous):
            if song <= 0 or song in queue:
                continue
            added = pending.pop(song)
            start = next((s for s in starts[song] if -2 <= s - t <= 30), None)
            if start is not None:
                plays.append(Departure(t, song, added, start, len(history) - 1))
                counts["fromHead"] += previous[0] == song
            else:
                counts["unmatched"] += 1
        for song in queue:
            if song > 0:
                pending.setdefault(song, t)
        previous = queue
    counts["stillQueued"] += len(pending)
    return history, plays


def segments(history, plays, duration, size):
    run = []
    for p, r in zip(plays, plays[1:]):
        gap = r.at - p.start
        if (p.song in size and p.song in duration and gap > 0
                and abs(gap - duration[p.song]) <= 15 and r.at > p.at):
            snapshots = history[p.index:r.index]
            promoted = any(r.song in q and q[0] != r.song and max(t, r.at - 60) < u
                           for (t, q), (u, _) in zip(snapshots, history[p.index + 1:r.index + 1]))
            run.append((p, r, snapshots, promoted))
        elif run:
            yield run
            run = []
    if run:
        yield run


def quantiles(values):
    a = sorted(values)
    return [round(a[int((len(a) - 1) * p)], 2) for p in (.1, .5, .9, .95)]


def schedule(p, q, t, duration, size):
    # Duplicate positions take time but the earliest demand covers the shared file.
    slots = [(p.song, p.start, 0)]
    seen = {p.song}
    start = max(t, p.start + duration[p.song] + 10)
    for rank, song in enumerate(q, 1):
        if song in size and song in duration and song not in seen:
            slots.append((song, start, rank))
            seen.add(song)
        start += duration.get(song, 210) + 10
    return slots


def intervals(snapshots, stop):
    for (t, q), (end, _) in zip(snapshots, snapshots[1:] + [(stop, ())]):
        if t < end:
            yield t, q, end


def transfers(run, duration, size, mbps, window, head=False, warm=False, *, admit_by=None, score_by=None):
    """Return the MiB available at each departure and any lag during the preceding song.

    The two optional maps supply first presentation times by block. Keep
    admission independent of scoring so both policies face the same test.
    """
    first = run[0][0].song
    got = {first: size[first]} if warm else {}
    previous, current = set(), first
    removed = downloaded = 0.
    results = []
    for p, r, snapshots, _ in run:
        late = False
        for t, q, end in intervals(snapshots, r.at):
            slots = schedule(p, q, t, duration, size)
            active = {s for s, _, _ in slots}
            for song in previous - active:
                amount = got.pop(song, 0)
                if song != current:
                    removed += amount
            previous, current = active, p.song
            anchor = max(t, p.start + duration[current] + 10)
            for now in range(t, end):
                capacity = mbps / 8.388608
                # The first queued song's due time rolls forward after the anchor expires.
                slide = max(0, now - anchor)
                for song, start, rank in slots:
                    slack = window + now - start - (slide if rank else 0)
                    if slack < 0 or capacity <= 0 or (head and rank > 1):
                        break
                    have = got.get(song, 0)
                    if have >= size[song]:
                        continue
                    if admit_by is None:
                        blocks = floor(slack * size[song] / duration[song]) + 1
                    else:
                        blocks = bisect_right(admit_by[song], slack)
                    take = min(capacity, max(0, min(size[song], blocks) - have))
                    capacity -= take
                    got[song] = have + take
                    downloaded += take
                elapsed = now + 1 - p.start
                if score_by is None:
                    need = min(1, max(0, elapsed / duration[current])) * size[current]
                else:
                    need = min(size[current], bisect_left(score_by[current], elapsed))
                if got.get(current, 0) + 1e-7 < need:
                    late = True
        results.append((got.get(r.song, 0), late))
    # Stop at the last observed handoff. Its target is known, the rest of the queue is censored.
    pending = sum(amount for song, amount in got.items() if song not in (current, run[-1][1].song))
    return results, downloaded, removed, pending


def simulate(run, duration, size, mbps, window, head=False, warm=False):
    trace, downloaded, removed, pending = transfers(run, duration, size, mbps, window, head, warm)
    results = []
    for index, (have, late) in enumerate(trace):
        _, r, _, promoted = run[index]
        full = have >= size[r.song] * .999999
        results.append((have >= min(1, size[r.song]), full, full and duration[r.song] >= 270,
                        full and promoted, index > 0 and late))
    return results, downloaded, removed, pending


def compare(runs, duration, size, rate, windows, warm):
    rows, baseline = [], []
    # Every comparison uses the same transitions, including ones with no change.
    for window, head in [(500, False), (500, True)] + [(w, False) for w in windows if w != 500]:
        points = []
        total = removed = pending = 0.
        affected = 0
        for run in runs:
            values, amount, loss, remaining = simulate(run, duration, size, rate, window, head, warm)
            if baseline:
                affected += any(v[1] != baseline[len(points) + i][1] for i, v in enumerate(values))
            points.extend(values)
            total += amount
            removed += loss
            pending += remaining
        if not baseline:
            baseline = points
        metrics = dict(zip(("first", "full", "longFull", "promotedFull", "behind"), map(sum, zip(*points))))
        rows.append(dict(mbps=rate, seconds=window, headOnly=head, warm=warm, **metrics,
                         fullOnlyHere=sum(a[1] and not b[1] for a, b in zip(points, baseline)),
                         fullOnlyDefault=sum(b[1] and not a[1] for a, b in zip(points, baseline)),
                         segmentsChanged=affected, pendingMiB=round(pending, 3),
                         removedMiB=round(removed, 3), downloadedMiB=round(total, 3)))
    return rows


def collect(paths, duration, size):
    counts = Counter()
    runs, all_plays = [], []
    for path in paths:
        counts["files"] += 1
        for events in rooms(path, counts):
            history, plays = match(events, counts)
            if any(p.song not in duration or p.song not in size for p in plays):
                raise ValueError("Matched departure lacks media metadata")
            runs.extend(segments(history, plays, duration, size))
            all_plays.extend(plays)
    if not runs:
        raise ValueError("No continuous handoffs")
    counts["plays"] = len(all_plays)
    counts["wait500"] = sum(p.at - p.queued >= 500 for p in all_plays)
    counts["segments"] = len(runs)
    counts["handoffs"] = sum(map(len, runs))
    counts["playedInterior"] = counts["handoffs"] - len(runs)
    return runs, all_plays, counts


def extract(logs, database):
    duration, size = library(database)
    runs, all_plays, counts = collect(sorted(logs.glob("*.txt")), duration, size)
    depth = Counter()
    for run in runs:
        for p, r, snapshots, promoted in run:
            counts["long"] += duration[r.song] >= 270
            counts["promoted"] += promoted
            for t, q, end in intervals(snapshots, r.at):
                depth[len(q)] += end - t
    counts["seconds"] = depth.total()
    quant = dict(duration=quantiles([duration[p.song] for p in all_plays]),
                 sizeMiB=quantiles([size[p.song] for p in all_plays]),
                 mbps=quantiles([size[p.song] * 8.388608 / duration[p.song] for p in all_plays]),
                 queuedSeconds=quantiles([p.at - p.queued for p in all_plays]),
                 depth=quantiles(depth.elements()))
    rows = []
    for rate in [2, 2.5, 4, 10, 50]:
        windows = [300, 350, 400, 450, 500, 600] if rate <= 4 else [400, 500, 600]
        rows.extend(compare(runs, duration, size, rate, windows, False))
    rows.extend(compare(runs, duration, size, 2.5, [400, 500], True))
    return {"counts": counts, "p10_p50_p90_p95": quant, "rows": rows}


def report(data):
    c = data["counts"]
    print(c)
    print(data["p10_p50_p90_p95"])
    controls = {(r["mbps"], r["warm"]): r for r in data["rows"] if r["seconds"] == 500 and not r["headOnly"]}
    print("Mbps warm seconds headOnly first% full% long% promoted behind "
          "removedGiB pendingGiB downloadedGiB onlyHere onlyDefault segmentsChanged")
    for r in data["rows"]:
        base = controls[r["mbps"], r["warm"]]
        if r["full"] - base["full"] != r["fullOnlyHere"] - r["fullOnlyDefault"]:
            raise ValueError("Inconsistent paired outcomes")
        print(r["mbps"], int(r["warm"]), r["seconds"], int(r["headOnly"]),
              *(round(100 * r[k] / c[n], 2) for k, n in
                [("first", "handoffs"), ("full", "handoffs"), ("longFull", "long")]),
              r["promotedFull"], r["behind"], round(r["removedMiB"]/1024, 2),
              round(r["pendingMiB"]/1024, 2), round(r["downloadedMiB"]/1024, 1),
              r["fullOnlyHere"], r["fullOnlyDefault"], r["segmentsChanged"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, help="private VRC log directory")
    parser.add_argument("--database", type=Path, help="read-only SWD library")
    parser.add_argument("--save", action="store_true", help="refresh aggregate evidence")
    args = parser.parse_args()
    if bool(args.logs) != bool(args.database) or (args.save and not args.logs):
        parser.error("Supply both --logs and --database for extraction")
    if args.logs:
        data = extract(args.logs, args.database)
        report(data)
        if args.save:
            OUTPUT.write_text(json.dumps(data, indent=2) + "\n", encoding="ascii", newline="\n")
        elif data != json.loads(OUTPUT.read_text(encoding="ascii")):
            raise SystemExit("Input or results differ from the archived aggregate")
    else:
        report(json.loads(OUTPUT.read_text(encoding="ascii")))
