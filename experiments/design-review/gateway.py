"""Aggregate text-format SWD events locally. Never export paths, IDs or raw lines."""
import argparse
import json
import re
from collections import Counter
from datetime import datetime
from pathlib import Path

EVENT = re.compile(rb' event_name=(playback_timing|block_demand_handoff|request_finished|block_race_started|block_race_finished|block_schedule|local_blocks_reused) ')
FIELD = re.compile(r' (\w+)=("(?:\\.|[^"\\])*"|\S+)')
# responseWriter.outcome can report a failure after sending the HTTP headers.
REQUEST_OUTCOMES = {"completed", "canceled", "expired", "failed", "aborted",
                    "incomplete", "blocked", "playback_info_failed"}
MIB = 1 << 20


def summarize(files):
    totals, outcomes, races = Counter(), Counter(), Counter()
    active, services = Counter(), set()
    gaps = {"GET": Counter(), "queue_head": Counter()}
    for file in files:
        totals["files"] += 1
        pending = {}
        schedules = {}
        with file.open("rb") as lines:
            for line in lines:
                event = EVENT.search(line)
                if not event:
                    continue
                row = dict(FIELD.findall(line.decode("utf8", errors="replace")))
                kind = event[1].decode()
                if row.get("event_name") != kind:
                    continue
                if kind in ("block_schedule", "block_race_started"):
                    service = row.get("session_id"), row.get("service_id")
                    stamp = datetime.fromisoformat(line.split(maxsplit=1)[0].decode())
                    if kind == "block_schedule":
                        if all(service) and "active" in row:
                            schedules[service] = stamp, int(row["active"])
                        continue
                    totals[kind] += 1
                    if all(service):
                        services.add(service)
                    if service in schedules:
                        last, count = schedules[service]
                        if 0 <= (stamp - last).total_seconds() <= 1:
                            active[str(count)] += 1
                    continue
                totals[kind] += 1
                if kind == "request_finished":
                    if row["method"] != "GET" or row["status"] not in ("200", "206"):
                        totals["excluded_requests"] += 1
                        continue
                    outcome = row["outcome"]
                    if outcome not in REQUEST_OUTCOMES:
                        raise ValueError("unknown outcome")
                    if outcome == "completed" and int(row["bytes"]) != int(row["content_length"]):
                        totals["length_mismatch"] += 1
                    if outcome == "canceled" and int(row["bytes"]) == 0:
                        totals["empty_canceled_" + row["status"]] += 1
                    outcomes[row["status"] + "_" + outcome] += 1
                elif kind == "block_race_finished":
                    winner = row["winner"]
                    if winner not in ("backup", "primary", "none"):
                        raise ValueError("unknown winner")
                    races[winner] += 1
                    races[winner + "_waste_bytes"] += int(row["waste_bytes"])
                elif kind == "local_blocks_reused":
                    totals["retained_bytes"] += int(row["retained_bytes"])
                else:
                    key = row["session_id"], row["service_id"], row["resource_key"]
                    if kind == "block_demand_handoff":
                        if row["reason"] != "source_gone":
                            totals["excluded_handoffs"] += 1
                            continue
                        if row["from"] not in gaps:
                            raise ValueError("unknown handoff origin")
                        lease = datetime.fromisoformat(row["lease_until"]) - datetime.fromisoformat(row["withdrawn_at"])
                        if lease.total_seconds() != 2:
                            totals["other_lease"] += 1
                        if key in pending:
                            gaps[pending[key]["from"]]["superseded"] += 1
                        pending[key] = row
                    elif key in pending:
                        prev = pending.pop(key)
                        bucket = gaps[prev["from"]]
                        start = datetime.fromisoformat(row["arrived_at"])
                        dt = (start - datetime.fromisoformat(prev["withdrawn_at"])).total_seconds()
                        if dt < 0:
                            bucket["out_of_order"] += 1
                        elif not int(prev["first_block"]) <= int(row["range_start"]) // MIB < int(prev["last_block"]):
                            bucket["outside_span"] += 1
                        else:
                            upper = next((t for t in (0.1, 0.5, 1, 2, 5, 10, 30) if dt <= t), None)
                            bucket[f"to_{upper}s" if upper else "later"] += 1
        for prev in pending.values():
            gaps[prev["from"]]["unmatched"] += 1
    if not totals["request_finished"]:
        raise ValueError("no matching text logs")
    return dict(totals=totals, get=outcomes, races=races, gaps=gaps,
                race_services=len(services), active_before_race=active)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("directory", type=Path)
    directory = parser.parse_args().directory
    files = (f for f in directory.glob("*.log*") if f.is_file() and re.search(r"\.log(?:\.\d+)?$", f.name))
    print(json.dumps(summarize(files), indent=2, sort_keys=True))
