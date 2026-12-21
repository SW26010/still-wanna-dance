"""Check playback delivery, first GET dispatches and missing reads in archived SWD logs."""
import argparse
from collections import Counter, defaultdict
from datetime import date, datetime
import json
from pathlib import Path
from statistics import median

from history import DATA
from queue_delivery import parse_range
from recovery import MIB, TIME, read_logs

OUTPUT = DATA / "scheduling.json"
TIMINGS = DATA / "reader-times.json"
EVENTS = {b"block_schedule", b"playback_timing", b"prefetch_started", b"request_finished"}


def playback_ranges(sessions):
    """Measure completed player responses, not unique files or upstream savings."""
    seen = set()
    hits = hit_bytes = nonzero = 0
    for session, rows in sessions.items():
        for t, e in rows:
            if (e["event_name"] != "request_finished"
                    or e["host"] != "api.udon.dance" or e["path"] != "/Api/Songs/play"):
                continue
            span = parse_range(t, e)
            if span is None:
                continue
            key = session, e["service_id"], e["request_id"]
            if key in seen:
                raise ValueError("Duplicate playback response")
            seen.add(key)
            if span.hit:
                hits += 1
                hit_bytes += span.hi - span.lo
                nonzero += span.lo > 0
    return dict(completed=len(seen), hits=hits, hitBytes=hit_bytes, hitNonzero=nonzero)


def prefixes(events):
    """Take at most one opening span per service/resource, before any second demand."""
    resources = defaultdict(list)
    for _, e in events:
        kind = e["event_name"]
        if kind == "block_schedule":
            if e["event"] != "started":
                continue
            key = e["block_key"].split("/")[0]
        else:
            if kind == "request_finished" and e["method"] != "GET":
                continue
            key = e.get("resource_key", "")
        if key.strip('"'):
            resources[e["service_id"], key].append(e)
    for group in resources.values():
        clock = group[0]
        if clock["event_name"] != "playback_timing":
            continue
        lo = int(clock["range_start"]) // MIB
        if (int(clock["range_end"]) + MIB - 1) // MIB - lo < 16:
            continue
        blocks = []
        for e in group[1:17]:
            if e["event_name"] != "block_schedule":
                break
            _, size, block = e["block_key"].split("/")
            if size != clock["media_bytes"] or int(e["work_bytes"]) != MIB:
                raise ValueError("Unexpected media size or nonstandard block")
            blocks.append(int(block))
        yield lo, blocks


def at_limit(events, i, previous):
    """Time to readability (or termination) and first release of an original slot."""
    start, job = events[i]
    own = other = None
    for j in range(i+1, len(events)):
        t, e = events[j]
        key, kind = e["block_key"], e["event"]
        if key in previous and kind != "sample" and other is None:
            # Retirement alone does not timestamp a released slot.
            if kind != "finished":
                raise ValueError("Ambiguous earlier execution")
            other = round(t-start, 1)
        if key == job["block_key"] and own is None:
            if kind == "sample" and e["reason"] == "readable_block" and int(e["work_bytes"]) == MIB:
                own = "readable"
            elif kind == "finished" and int(job["work_bytes"]) < MIB:
                own = "tail"
            elif kind == "retired":
                own = "retired"
            else:
                raise ValueError("Unclassified admission")
            # The scheduler emits the sample after execution cleanup. Its
            # BlockTime records Ready minus admission, truncated to whole ms.
            elapsed = int(e["block_time_ms"]) if own == "readable" else round(t-start, 1)
        if own and other is not None:
            return [own, elapsed, other]
    raise ValueError("Truncated observation at the limit")


def service_times(jobs):
    """Collect successful full blocks that started as the 16th active job."""
    active = {}
    for t, e in jobs:
        key, kind = e["block_key"], e["event"]
        if kind == "started":
            if key in active:
                raise ValueError("Ambiguous block start")
            active[key] = t, int(e["active"]), int(e["work_bytes"])
        elif kind in ("retired", "finished"):
            active.pop(key, None)
        elif kind == "sample" and e["reason"] == "readable_block":
            start = active.pop(key, None)
            if start and start[1:] == (16, MIB) and int(e["work_bytes"]) == MIB:
                resource, size, block = key.split("/")
                yield (resource, size), (start[0], int(block), int(e["block_time_ms"]))


def time_matrix(groups):
    """Keep adjacent timings paired, strip identities and observation order across groups."""
    ordered = sorted(row[2] for g in groups for row in g)
    matrix = []
    for group in groups:
        if len(group) < 32:
            continue
        first = sorted(group)[:32]
        if len({row[1] for row in first}) != 32 or min(row[2] for row in first) <= 0:
            raise ValueError("Repeated block or invalid service time")
        matrix.append([row[2] for row in first])
    return dict(full=len(ordered), groups=len(groups), medianMs=median(ordered), samplesMs=sorted(matrix))


def extract(root):
    sessions = read_logs(root, events=EVENTS, since=date(2026, 12, 1), through=date(2026, 12, 19))
    lengths, bypass = Counter(), Counter()
    ordered = from_zero = starts = blocking = 0
    full = []
    groups = []
    for rows in sessions.values():
        events = sorted(rows, key=TIME)
        for lo, blocks in prefixes(events):
            lengths[len(blocks)] += 1
            ordered += bool(blocks) and blocks == list(range(lo, lo+len(blocks)))
            from_zero += bool(blocks) and lo == 0

        services = defaultdict(list)
        for t, e in events:
            if e["event_name"] == "block_schedule":
                services[e["service_id"]].append((t, e))
        for jobs in services.values():
            files = defaultdict(list)
            for key, row in service_times(jobs):
                files[key].append(row)
            groups.extend(files.values())
            active = set()
            for i, (t, e) in enumerate(jobs):
                key = e["block_key"]
                if e["event"] in ("finished", "retired"):
                    active.discard(key)
                if e["event"] != "started":
                    continue
                starts += 1
                blocking += e["blocking"] == "true"
                opened = int(e["open"])
                if int(e["active"]) > opened:
                    if (e["blocking"] != "true" or key in active
                            or len(active) != opened or int(e["active"]) != opened+1):
                        raise ValueError("Cannot identify the preceding executions")
                    bypass[opened] += 1
                    if opened == 16:
                        lag = t - datetime.fromisoformat(e["wait_since"]).timestamp()*1000
                        full.append([round(lag, 1), *at_limit(jobs, i, active)])
                active.add(key)
    data = dict(playbackRanges=playback_ranges(sessions),
                firstGET=dict(prefixLengths=[lengths[n] for n in range(17)],
                             orderedNonempty=ordered, fromZeroNonempty=from_zero),
                started=starts, blocking=blocking, aboveOpen=sorted(map(list, bypass.items())),
                at16=dict(columns=["waitToDispatchMs", "outcome", "readableOrTerminationMs", "firstOtherFinishAfterStartMs"],
                          observations=sorted(full)))
    return data, time_matrix(groups)


def report(data):
    print("Completed player ranges at the play API:", data["playbackRanges"])
    span = data["firstGET"]
    counts = span["prefixLengths"]
    n = sum(counts[1:])
    print("GET spans, nonempty, 16 starts, ordered nonempty:", sum(counts), n, counts[16], span["orderedNonempty"])
    rows = data["at16"]["observations"]
    if dict(data["aboveOpen"])[16] != len(rows):
        raise ValueError("Full-capacity totals disagree")
    print("Starts, blocking, above open:", data["started"], data["blocking"], sum(n for _, n in data["aboveOpen"]))
    print("At 16:", Counter(kind for _, kind, _, _ in rows))
    print("Max dispatch delay (ms):", max(row[0] for row in rows))
    print("Median first previous finish (ms):", median(row[-1] for row in rows))
    # Even the upper endpoint of the sub-millisecond rounding interval
    # must be no later than the first old finish.
    print("Readable before any previous finish:", sum(k == "readable" and own+1 <= other for _, k, own, other in rows))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--logs", type=Path, help="private SWD debug logs")
    args = parser.parse_args()
    data = json.loads(OUTPUT.read_bytes())
    timings = json.loads(TIMINGS.read_bytes())
    if args.logs:
        observed, matrix = extract(args.logs)
        if observed != data or any(timings[k] != value for k, value in matrix.items()):
            raise SystemExit("Input or results differ from the archived observations")
    report(data)
    print("Successful standard blocks at 16, median ms, groups, groups with 32 timings:",
          timings["full"], timings["medianMs"], timings["groups"], len(timings["samplesMs"]))
