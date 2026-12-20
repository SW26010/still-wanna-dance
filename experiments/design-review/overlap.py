"""Reconstruct concurrency from completed SWD network attempts. Only totals leave memory."""
import argparse
import collections
import json
import math
import re
import statistics
from datetime import datetime
from pathlib import Path

from gateway import FIELD


def seconds(value):
    parts = re.findall(r"(\d+(?:\.\d+)?)(ns|µs|ms|s|m|h)", value)
    if not parts or "".join(n + u for n, u in parts) != value:
        raise ValueError("unexpected duration")
    scales = {"h": 3600, "m": 60, "s": 1, "ms": .001, "µs": 1.e-6, "ns": 1.e-9}
    return sum(float(n) * scales[u] for n, u in parts)


def read_attempts(root, through=None):
    by_session = collections.defaultdict(list)
    sizes = collections.Counter()
    for file in root.glob("*.log*"):
        if not re.search(r"\.log(?:\.\d+)?$", file.name):
            continue
        with file.open("rb") as lines:
            for line in lines:
                if through and line[:10] > through:
                    continue
                if b" event_name=block_initial_route " in line:
                    match = re.search(rb" candidates=(\d+)", line)
                    if match:
                        sizes[int(match[1])] += 1
                if b" event_name=resource_route_attempt " not in line:
                    continue
                text = line.decode("utf-8", "replace")
                row = dict(FIELD.findall(text))
                if row.get("source") != "download" or row.get("ip", '""') == '""' or not row.get("session_id"):
                    continue
                duration = seconds(row["duration"])
                end = datetime.fromisoformat(text.split()[0]).timestamp()
                if duration > 0:
                    by_session[row["session_id"], row["host"]].append(
                        (end-duration, end, row["ip"], row.get("network_failure") == "true",
                         row.get("bytes") == "1048576", duration))
    return by_session, sizes


def summarize(root):
    by_session, sizes = read_attempts(root)
    counts = collections.Counter()
    active = collections.Counter()
    pairs = []
    for records in by_session.values():
        running = []
        previous = {}
        for start, end, ip, failed, full, duration in sorted(records):
            running = [(t, k) for t, k in running if t > start]
            active[len(running) + 1] += 1
            counts["attempts"] += 1
            counts["overlap"] += bool(running)
            busy = any(k == ip for _, k in running)
            counts["same_ip"] += busy
            counts["failed"] += failed
            counts["distinct_ips_ge4"] += len({ip, *(k for _, k in running)}) >= 4
            # Greedy disjoint pairs on the same IP, without using latency
            # or success to decide membership. Keep both arrival orders.
            old = previous.pop(ip, None)
            current = (start, len(running), busy, failed, full, duration)
            if old and old[2] != busy and start-old[0] <= 60 and abs(old[1]-len(running)) <= 2:
                pairs.append((old,current) if busy else (current,old))
            else:
                previous[ip] = current
            running.append((end, ip))
    def quantiles(hist):
        n = hist.total()
        if not n:
            raise ValueError("no observations")
        ordered = sorted(hist.elements())
        return [n, *(ordered[math.ceil(p*n)-1] for p in (.5, .9, .95, .99))]
    def paired(rows):
        diffs = [round(1000*(b[5]-a[5]), 3) for a,b in rows if a[4] and b[4] and not (a[3] or b[3])]
        return dict(n=len(rows), full=len(diffs), failures=[sum(p[i][3] for p in rows) for i in (0,1)],
                    median_ms=statistics.median(diffs) if diffs else None, slower=sum(d>0 for d in diffs))
    return dict(counts=counts, concurrent=quantiles(active), candidates=quantiles(sizes),
                pairs=paired(pairs), busyFirst=paired([p for p in pairs if p[1][0]<p[0][0]]),
                idleFirst=paired([p for p in pairs if p[0][0]<=p[1][0]]))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    print(json.dumps(summarize(parser.parse_args().directory), sort_keys=True, indent=2))
