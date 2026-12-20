"""Count full queue blocks later covered by complete player ranges. No identifiers are exported."""
import argparse
from bisect import bisect_left
from collections import Counter, defaultdict
from datetime import date, datetime
import json
from math import inf
from pathlib import Path
import re
from statistics import median
from typing import NamedTuple

from history import DATA
from overlap import seconds
from recovery import MIB, TIME, read_logs

OUTPUT = DATA / "queue-delivery.json"
EVENTS = {b"queue_started", b"queue_stopped", b"queue_updated", b"queue_song_started",
          b"queue_song_canceled", b"queue_song_discarded", b"queue_song_ready", b"queue_song_failed",
          b"prefetch_started", b"prefetch_finished", b"playback_timing", b"block_schedule", b"request_finished"}


class Range(NamedTuple):
    start: float
    end: float
    lo: int
    hi: int  # exclusive
    size: int
    hit: bool


class Observation(NamedTuple):
    resource: tuple
    block: int
    position: int  # one-based at dispatch
    ahead: float  # ms from dispatch to projected use
    queue_gap: float  # ms from completion to nearest queue update
    delay: float  # ms to start of first qualifying response or infinity
    hit: bool


def parse_range(t, row):
    if (row["method"] != "GET" or row["status"] != "206" or row["outcome"] != "completed"
            or not row["user_agent"].strip('"').startswith("NSPlayer/")):
        return None
    match = re.fullmatch(r'bytes (\d+)-(\d+)/(\d+)', row["content_range"].strip('"'))
    if not match:
        return None
    lo, hi, size = map(int, match.groups())
    if lo > hi or hi >= size or hi-lo+1 != int(row["bytes"]) or row["bytes"] != row["content_length"]:
        return None
    return Range(t - 1000 * seconds(row["elapsed"]), t, lo, hi+1, size, row["cache"] == "HIT")


def annotate(records):
    epoch = 0
    for t, e in sorted(records, key=TIME):
        kind = e["event_name"]
        if kind in ("queue_started", "queue_stopped") or (kind == "queue_updated" and e["reset"] == "true"):
            epoch += 1
        yield t, epoch, e


def index(events):
    first = defaultdict(lambda: inf)
    reads, starts, changes = defaultdict(list), defaultdict(list), defaultdict(list)
    for t, epoch, e in events:
        kind = e["event_name"]
        if kind == "queue_updated":
            changes[epoch].append(t)
        if kind == "block_schedule" and e["event"] == "started":
            key, _, block = e["block_key"].split("/")
            starts[e["service_id"], key, int(block)].append(t)
        if kind not in ("request_finished", "playback_timing") or not e.get("resource_key", "").strip('"'):
            continue
        res = e["service_id"], e["resource_key"]
        # Include canceled GETs and the earlier resolver in the exclusion, even across queue resets.
        if kind == "playback_timing":
            first[res] = min(first[res], datetime.fromisoformat(e["arrived_at"]).timestamp() * 1000)
        elif e["method"] == "GET":
            first[res] = min(first[res], t - 1000 * seconds(e["elapsed"]))
            if response := parse_range(t, e):
                reads[epoch, res].append(response)
    return first, reads, starts, changes


def measure(records, counts):
    events = list(annotate(records))
    first, reads, starts, changes = index(events)
    queue, behind, songs, active, jobs = [], {}, {}, defaultdict(dict), {}
    previous = None
    for t, epoch, e in events:
        kind = e["event_name"]
        if epoch != previous:
            behind.clear()
            songs.clear()
            active.clear()
            jobs.clear()
            previous = epoch
        if kind == "queue_updated":
            queue = list(map(int, re.findall(r"-?\d+", e["song_ids"])))
            if len(queue) != int(e["song_count"]):
                raise ValueError("Missing queue positions")
            behind = {s: behind.get(s, t) for s in queue[1:] if s > 0 and queue.count(s) == 1}
        elif kind == "queue_song_started":
            songs[e["trace_id"]] = int(e["song_id"])
        elif kind in ("queue_song_canceled", "queue_song_discarded", "queue_song_ready", "queue_song_failed"):
            songs.pop(e["trace_id"], None)
        elif kind == "prefetch_started":
            counts["prefetch"] += 1
            trace = e["trace_id"]
            if songs.get(trace) == int(e["song_id"]):
                active[e["service_id"], e["resource_key"]][trace] = songs[trace]
                counts["linked"] += 1
        elif kind == "prefetch_finished":
            active[e["service_id"], e["resource_key"]].pop(e["trace_id"], None)
        if kind != "block_schedule":
            continue

        task = e["service_id"], e["block_key"]
        key, size, number = e["block_key"].split("/")
        res, block = (e["service_id"], key), int(number)
        job = jobs.pop(task, None)
        if e["event"] == "started":
            if (len(active[res]) != 1 or e["blocking"] != "false" or e["opportunistic"] != "false"
                    or e["prepare_ahead_ms"] != "500000"):
                continue
            trace, song = next(iter(active[res].items()))
            if song in behind and trace in songs:
                ahead = datetime.fromisoformat(e["ready_by"]).timestamp()*1000 - t
                jobs[task] = t, trace, song, queue.index(song)+1, ahead
        elif e["event"] == "sample":
            counts["samples"] += 1
            if job is None:
                continue
            start, trace, song, rank, ahead = job
            counts["startedBehind"] += 1
            if trace not in songs or active[res].get(trace) != song or behind.get(song, inf) > start:
                continue
            counts["stillBehind"] += 1
            if (e["reason"] != "readable_block" or int(e["work_bytes"]) != MIB
                    or e["blocking"] != "false" or first[res] <= t):
                continue
            # Count this execution only if one later response contains the entire block.
            candidates = [r for r in reads[epoch, res] if r.start > t and r.size == int(size)
                          and r.lo <= block*MIB and r.hi >= (block+1)*MIB]
            times = starts[*res, block]
            pos = bisect_left(times, t)
            restart = times[pos] if pos < len(times) else inf
            matched = [r for r in candidates if r.end < restart]
            if candidates and not matched:
                counts["restartedBeforeResponse"] += 1
            gap = min((abs(u-t) for u in changes[epoch]), default=inf)
            delay = min((r.start-t for r in matched), default=inf)
            yield Observation((epoch, *res), block, rank, ahead, gap, delay, any(r.hit for r in matched))


def summarize(rows):
    matched = [r for r in rows if r.delay < inf]
    return dict(blocks=len(rows), covered=len(matched), hits=sum(r.hit for r in matched),
                media=len({r.resource for r in rows}), coveredMedia=len({r.resource for r in matched}),
                delayMedianMs=round(median(r.delay for r in matched)) if matched else None)


def extract(root):
    sessions = read_logs(root, events=EVENTS, since=date(2026, 12, 1), through=date(2026, 12, 19))
    rows, by_session, counts = [], [], Counter()
    for number, events in enumerate(sessions.values()):
        group = list(measure(events, counts))
        if group:
            by_session.append([len(group), sum(r.delay < inf for r in group)])
            rows.extend(r._replace(resource=(number, *r.resource)) for r in group)
    if not rows or not all(0 < r.ahead <= 500000 for r in rows):
        raise ValueError("Unexpected window or empty log batch")
    return dict(counts=dict(counts), all=summarize(rows), bySession=sorted(by_session),
                distinctBlocks=len({(r.resource, r.block) for r in rows}),
                second=summarize([r for r in rows if r.position == 2]),
                later=summarize([r for r in rows if r.position > 2]),
                byAhead={str(hi): summarize([r for r in rows if lo*1000 < r.ahead <= hi*1000])
                         for lo, hi in [(0, 300), (300, 400), (400, 450), (450, 500)]},
                awayFromUpdates=summarize([r for r in rows if r.queue_gap > 3000]))


def report(data):
    print(data["counts"])
    for label in ("all", "second", "later", "awayFromUpdates"):
        row = data[label]
        print(label, row, round(100 * row["covered"] / row["blocks"], 2) if row["blocks"] else None)
    groups = list(data["byAhead"].values())
    print("Ahead upper bound in seconds", data["byAhead"])
    for metric in ("blocks", "covered", "hits"):
        if sum(g[metric] for g in groups) != data["all"][metric]:
            raise ValueError("Ahead totals differ")
    n, used = [sum(data["byAhead"][k][key] for k in ("450", "500")) for key in ("blocks", "covered")]
    print("400–500 s, covered / total, %", used, n, round(100*used/n, 2) if n else None)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, help="private SWD debug logs")
    args = parser.parse_args()
    data = json.loads(OUTPUT.read_bytes())
    if args.logs:
        if extract(args.logs) != data:
            raise SystemExit("Input or results differ from the archived aggregate")
        print("Queue delivery matched.")
    report(data)
