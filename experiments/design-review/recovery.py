"""Replay serial handoffs from private debug logs. Only anonymous summaries leave memory."""
import argparse
from bisect import bisect_left, bisect_right
from collections import Counter, defaultdict
from datetime import date, datetime, timedelta
import json
from math import ceil
from operator import itemgetter
from pathlib import Path
import re

from history import DATA, compare, ewma
from overlap import FIELD, seconds

EVENTS = {b"block_schedule", b"block_initial_route", b"block_retry", b"block_race_started",
          b"block_race_finished", b"resource_route_attempt"}
TIME = itemgetter(0)
MIB = 1 << 20
EARLY = .2  # Subtracting a monotonic duration from the wall clock can put a start just before dispatch.


def window(rows, lo, hi):
    return rows[bisect_left(rows, lo, key=TIME):bisect_right(rows, hi, key=TIME)]


def times(ms):
    values = sorted(ms)
    return [round(values[ceil(len(values) * p) - 1], 2) for p in (.5, .95)] if values else []


def read_logs(root, *, events=EVENTS, since=None, through=None):
    sessions = defaultdict(list)
    for path in sorted(root.glob("*.log*")):
        if not re.search(r"\.log(?:\.\d+)?$", path.name):
            continue
        with path.open("rb") as lines:
            for line in lines:
                kind = line.partition(b" event_name=")[2].partition(b" ")[0].rstrip()
                if kind not in events:
                    continue
                row = dict(FIELD.findall(line.decode("utf8", "replace")))
                if not row.get("session_id"):
                    continue
                if kind == b"block_schedule" and row["event"] not in ("started", "retired", "sample", "finished"):
                    continue
                stamp = datetime.fromisoformat(line.split(maxsplit=1)[0].decode())
                row["day"] = stamp.date()
                if (since and row["day"] < since) or (through and row["day"] > through):
                    continue
                sessions[row["session_id"]].append((stamp.timestamp() * 1000, row))
    return sessions


def prior_ranks(sessions):
    daily = defaultdict(lambda: defaultdict(list))
    for records in sessions.values():
        for t, e in records:
            if (e["event_name"] == "resource_route_attempt" and e["source"] in ("download", "sample")
                    and e.get("ip", '""') != '""' and e["bytes"] == str(MIB) and e["network_failure"] == "false"):
                daily[e["day"]][e["host"], e["ip"]].append((t, seconds(e["duration"])))
    ranks = {}
    for day, routes in daily.items():
        ordered = sorted(routes, key=lambda k: ewma(routes[k]))
        ranks[day+timedelta(days=1)] = {
            route: (i+1, len(routes[route]), round(1000*ewma(routes[route]), 1))
            for i, route in enumerate(ordered[:10])}
    pairs = []
    month = {d: v for d, v in daily.items() if d.isoformat().startswith("2026-12")}
    for p in compare(month)["pairs"]:
        day = next(d for d in month if d.day == p["day"])
        tomorrow = day + timedelta(days=1)
        leader = next(iter(ranks[tomorrow]))
        series = sorted(month[tomorrow][leader])
        pairs.append([day.day, *ranks[tomorrow][leader][1:], len(series),
                      round(series[0][1]*1000, 1) if series else None, p["leader_rank"]])
    return ranks, pairs


def group(records):
    """Bound each job by its own start and termination, even across file rotations."""
    jobs, active = [], {}
    attempts, launches, samples = [], defaultdict(list), []
    for t, e in sorted(records, key=TIME):
        kind = e["event_name"]
        if kind == "resource_route_attempt":
            if e["source"] == "download" and e.get("ip", '""') != '""':
                e.update(start=t-1000*seconds(e["duration"]), end=t, failed=e["network_failure"] == "true",
                         full=e["network_failure"] == "false" and e["bytes"] == str(MIB))
                attempts.append(e)
            continue
        if kind == "block_schedule":
            k, _, b = e["block_key"].split("/")
            key = k, b
            kind = e["event"]
            if kind == "started":
                job = {"start": t, "key": e["block_key"], "service": e["service_id"]}
                active[key] = job
                jobs.append(job)
                continue
            if kind == "sample":
                samples.append((t, key))
        else:
            key = e["resource_key"], e["block"]
            if kind == "block_initial_route":
                launches[e["host"], e["ip"]].append((t, e))
            elif kind == "block_race_started":
                launches[e["upstream_host"], e["new_ip"]].append((t, e))
        job = active.get(key)
        if not job:
            continue
        if (e.get("service_id", job["service"]) != job["service"] or
                e.get("block_key", job["key"]) != job["key"]):
            active.pop(key)
        elif kind in ("retired", "finished"):
            active.pop(key)
        elif kind == "block_initial_route":
            if "first" in job:
                job["ambiguous"] = True
            job["first"] = (t, e)
        elif kind == "block_retry":
            job.setdefault("retry", t)
        elif kind == "block_race_started":
            job["race"] = True
        elif kind == "block_race_finished":
            job["race"] = True
            job["winner"] = e["winner"]
        elif kind == "sample":
            job["sample"] = t
            active.pop(key)
    return jobs, attempts, launches, samples


class Join:
    def __init__(self, attempts, launches, samples):
        self.launches, self.samples = launches, samples
        self.completions = [(a["end"], a) for a in attempts if a["full"]]
        self.starts, self.incomplete, self.by_route, self.full = (defaultdict(list) for _ in range(4))
        for a in sorted(attempts, key=itemgetter("start")):
            self.starts[a["host"]].append((a["start"], a))
            self.by_route[a["host"], a["ip"]].append((a["start"], a))
        for a in attempts:  # sorted by finish
            if not a["full"]:
                self.incomplete[a["host"]].append((a["end"], a))
            if a["full"]:
                self.full[a["host"], a["ip"]].append((a["end"], a))

    def first(self, t, e, width):
        key = e["host"], e["ip"]
        candidates = window(self.by_route[key], t-EARLY, t+width)
        if len(candidates) == 1:
            start, a = candidates[0]
            owners = window(self.launches[key], start-width, start+EARLY)
            if len(owners) == 1 and owners[0][1] is e:
                return a

    def serial(self, a, ready, width, retry=None):
        """Accept only one-to-one transitions. Never choose the closest of several."""
        path = [a]
        while not a["full"]:
            end, host = a["end"], a["host"]
            # A neutral outcome can only bridge attempts at an explicit same-job retry.
            if not a["failed"]:
                if retry is None or not 0 <= retry-end <= width or a["bytes"] != "0":
                    return
                retry = None
            following = window(self.starts[host], end-EARLY, end+width)
            if len(following) != 1:
                return
            start, b = following[0]
            if start <= a["start"] or b["end"] <= end or b["end"] > ready:
                return
            if window(self.launches[host, b["ip"]], start-width, start+EARLY):
                return
            if len(window(self.incomplete[host], start-width, start+EARLY)) != 1:
                return
            path.append(b)
            a = b
        if (retry is None and 0 <= ready-a["end"] <= width
                and len(window(self.completions, ready-width, ready)) == 1
                and len(window(self.samples, a["end"], a["end"]+width)) == 1):
            return path

def replay_logs(root, through=None):
    sessions = read_logs(root, through=through)
    ranks, pairs = prior_ranks(sessions)
    totals, outcomes, delays = Counter(), defaultdict(Counter), defaultdict(list)
    by_day, windows, counts = defaultdict(Counter), defaultdict(Counter), defaultdict(Counter)
    leaders, paths, cases, failure_probabilities = [], [], [], []
    first_seconds = Counter()
    for records in sessions.values():
        jobs, attempts, launches, samples = group(records)
        join = Join(attempts, launches, samples)
        dispatches = sum(e["event_name"] == "block_initial_route" for _, e in records)
        totals["initial_events"] += dispatches
        totals["sessions_with_initial"] += int(bool(dispatches))
        for j in jobs:
            ready, retry = j.get("sample"), j.get("retry")
            if retry is not None:
                key = "with_dispatch_logging" if dispatches else "without_dispatch_logging"
                totals[key] += 1
                if ready is not None:
                    delays[key].append(ready - retry)
            if "first" not in j or j.get("ambiguous"):
                continue
            t, e = j["first"]
            totals["bounded"] += 1
            route = e["host"], e["ip"]
            totals["shifted_candidates"] += bool(window(join.by_route[route], t+100-EARLY, t+110))
            for width in (2, 10, 25):
                a = join.first(t, e, width)
                if not a:
                    continue
                w = windows[str(width)]
                w["joined"] += 1
                w["failures"] += a["failed"]
                path = None
                if a["failed"] and ready is not None and not j.get("race"):
                    path = join.serial(a, ready, width, retry)
                    w["chains"] += bool(path)
                if width != 10:
                    continue
                day = e["day"].isoformat()
                by_day[day]["joined"] += 1
                delays["dispatch_skew"].append(a["start"]-t)
                if a["full"] and not j.get("race") and ready is not None:
                    totals["full_sample"] += 1
                    totals["sample_within_10ms"] += 0 <= ready-a["end"] <= 10
                prior = ranks.get(e["day"], {}).get(route)
                leader = e["ip"] == e["lowest_loss_ip"]
                strong = leader and float(e["probability"]) >= .5
                status = "failed" if a["failed"] else "full" if a["full"] else "other"
                for label, include in (("all", True), ("lowest", leader), ("majority", strong),
                                       ("prior_first", prior and prior[0] == 1), ("prior_ten", prior)):
                    if include:
                        outcomes[label][status] += 1
                if strong and a["full"] and ready is not None:
                    history = join.full[route]
                    i = bisect_left(history, t, key=TIME)
                    if i:
                        end, last = history[i-1]
                        leaders.append(dict(probability=round(float(e["probability"]), 5),
                                            last_ms=round(end-last["start"], 2), age_ms=round(t-end, 2),
                                            current_ms=round(a["end"]-a["start"], 2), ready_ms=round(ready-t, 2)))
                if not a["failed"]:
                    continue
                failure_probabilities.append(float(e["probability"]))
                by_day[day]["failed"] += 1
                if ready is None:
                    totals["no_sample"] += 1
                    continue
                by_day[day]["readable"] += 1
                if ready < a["end"]:
                    raise ValueError("sample precedes failure")
                delays["after_failure"].append(ready-a["end"])
                if j.get("race"):
                    totals["race_" + j.get("winner", "unknown")] += 1
                    continue
                totals["serial_readable"] += 1
                if not path:
                    continue
                paths.append(path)
                by_day[day]["chains"] += 1
                by_day[day]["beyond_two"] += len(path) > 2
                if len(path) > 2 and all(b["failed"] for b in path[:-1]):
                    by_day[day]["repeated_failures"] += 1
                    delays["after_second_failure"].append(ready-path[1]["end"])
                counts["with_marker" if retry else "without_marker"][str(len(path))] += 1
                totals["distinct_ips"] += len({b["ip"] for b in path}) == len(path)
                totals["first_ip_changed"] += path[1]["ip"] != a["ip"]
                first_seconds[str(round((a["end"]-t)/1000))] += 1
                delays["first_failure"].append(a["end"]-t)
                delays["next_start"].append(path[1]["start"]-a["end"])
                delays["remaining"].append(ready-a["end"])
                delays["to_readable"].append(ready-t)
                if prior:
                    cases.append(dict(prior=prior, probability=round(float(e["probability"]), 6),
                                      attempts=[[round(b["start"]-t, 2), round(b["end"]-t, 2),
                                                 -1 if b["failed"] else int(b["full"])] for b in path],
                                      distinct_ips=len({b["ip"] for b in path}),
                                      retry_ms=None if retry is None else round(retry-t, 2),
                                      ready_ms=round(ready-t, 2)))
    unique = {id(a) for path in paths for a in path}
    if len(unique) != sum(map(len, paths)):
        raise ValueError("attempt reused across chains")
    return dict(totals=totals, previous_leaders=pairs, outcomes=outcomes, days=by_day, windows=windows, attempts=counts,
                delays={k: [len(v), *times(v)] for k, v in delays.items()},
                readable_by_ms={str(s): sum(t <= s for t in delays["after_failure"])
                                for s in (1000, 3000, 5000, 10000, 30000)},
                first_seconds=first_seconds, max_failed_probability=round(max(failure_probabilities), 7),
                majority_pairs=len(leaders),
                majority_over_3s=sum(x["current_ms"] > 3000 for x in leaders),
                majority_ms=times(x["current_ms"] for x in leaders),
                slowest_majority=max(leaders, key=itemgetter("current_ms")),
                prior_ten_cases=sorted(cases, key=itemgetter("prior")))


def replay_trial(path):
    """Extract the failed baseline leader from the archived synchronous three-way trial."""
    rows = [json.loads(line) for line in path.read_bytes().splitlines()]
    base = [r["current"] for r in rows]
    leaders = [a for a in base if a["Rank"] == 1]
    i, = [i for i, a in enumerate(base) if a["Rank"] == 1 and not a["ok"]]
    a = base[i]
    arms = [rows[i][k] for k in ("current", "bit", "width")]
    recent = base[i-4:i]
    if (len({x["I"] for x in arms}) != 3 or not all(x["ok"] and x["body"] == MIB for x in arms[1:])
            or len(recent) != 4 or not all(x["I"] == a["I"] and x["ok"] for x in recent)
            or a["outcome"] != "TimeoutError"):
        raise ValueError("unexpected trial sequence")
    return dict(rounds=len(base), baseline_success=sum(x["ok"] for x in base), leader_picks=len(leaders),
                leader_success=sum(x["ok"] for x in leaders), failure_round=i+1,
                probability=round(a["P"], 6), prior_ms=[round(x["secs"]*1000, 2) for x in recent],
                age_ms=round((a["when"]-recent[-1]["when"]-recent[-1]["secs"])*1000, 2),
                skew_us=round((max(x["when"] for x in arms)-min(x["when"] for x in arms))*1e6),
                elapsed_ms=[round(x["secs"]*1000, 2) for x in arms], timeout_body=a["body"])


def fixed_order(panel):
    """Freeze calibration order, reveal the next measured cell only after failure."""
    warm, *rows = panel["cells"]
    order = sorted((i for i, cell in enumerate(warm) if cell[1] == -1), key=lambda i: warm[i][0])
    return [next((n for n, i in enumerate(order, 1) if row[i][1] == -1), None) for row in rows]


def replay_case(case, limit):
    """Keep the observed order and cut the trace at a fixed attempt budget."""
    attempts = case["attempts"]
    if attempts[0][2] != -1 or attempts[-1][2] != 1 or not 0 <= case["ready_ms"]-attempts[-1][1] <= 10:
        raise ValueError("invalid endpoints")
    for (_, end, status), (start, _, _) in zip(attempts, attempts[1:]):
        if status not in (-1, 0) or not -EARLY <= start-end <= 10:
            raise ValueError("invalid transition")
        if status == 0 and (case["retry_ms"] is None or not 0 <= case["retry_ms"]-end <= 10):
            raise ValueError("missing retry event")
    return case["ready_ms"] if len(attempts) <= limit else None


def report(data):
    log = data["log"]
    days = list(log["days"].values())
    joined, failed, readable, chains, later = [sum(d[k] for d in days)
                                              for k in ("joined", "failed", "readable", "chains", "beyond_two")]
    assert log["windows"]["10"] == dict(joined=joined, failures=failed, chains=chains)
    t = log["totals"]
    assert failed == readable+t["no_sample"]
    assert readable == t["serial_readable"]+t["race_backup"]+t["race_primary"]
    assert log["delays"]["after_failure"][0] == readable
    counts = Counter()
    for group in log["attempts"].values():
        counts.update(group)
    assert counts.total() == chains and chains-counts["2"] == later
    assert sum(log["first_seconds"].values()) == chains
    repeated = sum(d.get("repeated_failures", 0) for d in days)
    assert repeated == log["delays"]["after_second_failure"][0]
    print("First joined / network failures / same job readable / serial chains", joined, failed, readable, chains)
    worst = max(days, key=itemgetter("failed"))
    print("Without the highest failure count day", joined-worst["joined"], failed-worst["failed"],
          readable-worst["readable"], chains-worst["chains"], "beyond two", later-worst["beyond_two"])
    print("Readable within ms after failure", log["readable_by_ms"])
    print("Serial completions at attempt", dict(sorted(counts.items())))
    print("Only network failures before completion, at least three attempts", repeated,
          "outside the peak day", repeated-worst.get("repeated_failures", 0))
    for case in log["prior_ten_cases"]:
        print("Prior rank", case["prior"][0], "attempts [start, end, status]", case["attempts"],
              "ms to readable under 1/2/3 attempts", [replay_case(case, n) for n in (1, 2, 3)])
    print("Slowest majority pick", log["slowest_majority"])
    print("Archived synchronous trial", data["trial"])
    for name, panel in json.loads((DATA/"panels.json").read_bytes()).items():
        print(name, "first complete rank in calibration order", fixed_order(panel))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--logs", type=Path)
    parser.add_argument("--through", type=date.fromisoformat, help="last included log date (YYYY-MM-DD)")
    parser.add_argument("--leaders", type=Path)
    args = parser.parse_args()
    data = json.loads((DATA/"recovery.json").read_bytes())
    if args.logs:
        if json.loads(json.dumps(replay_logs(args.logs, args.through))) != data["log"]:
            raise SystemExit("Log summaries differ")
        print("Log summaries matched")
    if args.leaders:
        if replay_trial(args.leaders) != data["trial"]:
            raise SystemExit("Trial summary differs")
        print("Trial summary matched")
    report(data)
