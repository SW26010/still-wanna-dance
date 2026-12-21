"""Check linear block times against MP4 presentation times. Export counts only."""
import argparse
from bisect import bisect_left, bisect_right
from collections import Counter
from contextlib import closing
import json
from math import ceil, floor
from pathlib import Path
import sqlite3

import window

OUTPUT = window.OUTPUT.with_name("media-timing.json")


def indexes(root):
    media, counts = {}, Counter()
    for path in sorted(root.glob("part-*.jsonl")):
        with path.open("rb") as lines:
            for line in lines:
                m = json.loads(line)
                if not m.get("catalogSeconds"):
                    continue
                counts["matched"] += 1
                if not m["progressive"]:
                    continue
                key, size, duration = m["key"], m["bytes"] / window.MIB, m["catalogSeconds"]
                # Opening the file needs block zero regardless of its first sample.
                pts = [row[0] for row in m["blocks"]]
                if key in media or len(pts) != ceil(size) or any(t is None for t in pts):
                    raise ValueError("Duplicate or incomplete MP4 index")
                pts[0] = 0
                if any(a > b for a, b in zip(pts, pts[1:])):
                    raise ValueError("Presentation times are not ordered after the opening block")
                media[key] = (size, duration, pts)
                counts["progressive"] += 1
                counts["blocksAfterFirst"] += len(pts) - 1
                counts["strictAfterFirst"] += all(a < b for a, b in zip(pts[1:], pts[2:]))
                linear = min(len(pts), floor(500 * size / duration) + 1)
                indexed = bisect_right(pts, 500)
                counts["sameOpeningWindow"] += linear == indexed
                counts["blocksOnlyLinear"] += max(linear - indexed, 0)
                counts["blocksOnlyIndexed"] += max(indexed - linear, 0)
    if not media:
        raise ValueError("Missing MP4 indexes")
    return media, counts


def complete(run, duration, size, pts):
    # Exclude a whole segment if any transfer could use a different file.
    for p, r, snapshots, _ in run:
        if p.song not in pts or r.song not in pts:
            return False
        for _, queue in snapshots:
            if any(s in duration and s in size and s not in pts for s in queue):
                return False
    return True


def prefix_counts(targets, duration, size, pts):
    # Count file blocks starting strictly before the end of the prefix.
    # This diagnostic has no effect on admission or scoring.
    counts = Counter()
    for song in targets:
        linear = min(ceil(size[song]), ceil(20 * size[song] / duration[song]))
        indexed = bisect_left(pts[song], 20)
        counts["linearTooFew"] += linear < indexed
        counts["same"] += linear == indexed
        counts["linearTooMany"] += linear > indexed
    return counts


def compare(runs, duration, size, pts, mbps, seconds):
    # Each triple counts occurrences under linear timing, linear only and indexed only.
    counts = {key: [0, 0, 0] for key in ("first", "10s", "20s", "30s", "full", "behind")}

    def record(key, a, b):
        counts[key][0] += a
        counts[key][1] += a and not b
        counts[key][2] += b and not a

    changed = 0
    for run in runs:
        args = run, duration, size, mbps, seconds
        linear = window.transfers(*args, score_by=pts)[0]
        indexed = window.transfers(*args, admit_by=pts, score_by=pts)[0]
        for i, (_, r, _, _) in enumerate(run):
            (a, late_a), (b, late_b) = linear[i], indexed[i]
            changed += round(a * window.MIB) != round(b * window.MIB)
            length = size[r.song]
            record("first", a >= min(1, length), b >= min(1, length))
            for target in (10, 20, 30):
                need = min(length, bisect_left(pts[r.song], target))
                record(f"{target}s", a >= need, b >= need)
            record("full", a >= length, b >= length)
            if i:
                record("behind", late_a, late_b)
    return dict(mbps=mbps, seconds=seconds, handoffsWithDifferentBytes=changed, **counts)


def extract(logs, database, root):
    media, scan = indexes(root)
    duration, size = window.library(database)
    pts = {}
    with closing(sqlite3.connect(database.resolve().as_uri() + "?mode=ro", uri=True)) as db:
        for song, key in db.execute("SELECT song_id, md5 FROM song_media"):
            if key in media and media[key][:2] == (size.get(song), duration.get(song)):
                pts[song] = media[key][2]
    paths = sorted(p for p in logs.glob("output_log_*.txt")
                   if "output_log_2026-05-17" <= p.name < "output_log_2026-12-21")
    runs, _, source = window.collect(paths, duration, size)
    archive = json.loads(window.OUTPUT.read_bytes())["counts"]
    if any(n != archive[k] for k, n in source.items()):
        raise ValueError("Queue source differs from the archived window study")
    kept = [run for run in runs if complete(run, duration, size, pts)]
    if not kept:
        raise ValueError("No fully matched segments")
    targets = [r.song for run in kept for _, r, _, _ in run]
    cohort = dict(segments=len(kept), handoffs=len(targets), playedInterior=len(targets) - len(kept),
                  distinctTargetSongs=len(set(targets)), blocksFor20s=prefix_counts(targets, duration, size, pts))
    rows = [compare(kept, duration, size, pts, rate, 500) for rate in (2, 2.5, 4, 10, 50)]
    rows.extend(compare(kept, duration, size, pts, 2.5, w) for w in (100, 200, 300, 400, 600))
    return dict(scan=scan, cohort=cohort, columns=["linear", "onlyLinear", "onlyIndexed"], rows=rows)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, required=True, help="private VRC log directory")
    parser.add_argument("--database", type=Path, required=True, help="read-only SWD library")
    parser.add_argument("--index", type=Path, required=True, help="media-map part files")
    parser.add_argument("--save", action="store_true", help="refresh aggregate evidence")
    args = parser.parse_args()
    data = extract(args.logs, args.database, args.index)
    if args.save:
        OUTPUT.write_text(json.dumps(data, indent=2) + "\n", encoding="ascii", newline="\n")
    elif data != json.loads(OUTPUT.read_bytes()):
        raise SystemExit("Input or results differ from the archived aggregate")
    print(data["scan"], data["cohort"])
    for row in data["rows"]:
        print(row)
