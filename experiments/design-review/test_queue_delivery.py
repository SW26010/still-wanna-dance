"""Only full, unambiguous player responses after a queued download count as coverage."""
from collections import Counter
import json
import unittest

from queue_delivery import MIB, OUTPUT, measure


def events(*, player="NSPlayer/1", outcome="completed", lo=0, size=2*MIB):
    common = dict(service_id="service", resource_key="file")
    block = dict(service_id="service", block_key=f"file/{2*MIB}/1", blocking="false")
    queue = dict(trace_id="trace", song_id="2")
    return [
        (0, dict(event_name="queue_updated", song_count="2", song_ids='"[1 2]"', reset="false")),
        (1, dict(event_name="queue_song_started", **queue)),
        (2, dict(event_name="prefetch_started", **common, **queue)),
        (100, dict(event_name="block_schedule", event="started", opportunistic="false",
                   ready_by="1970-01-01T00:08:20+00:00", prepare_ahead_ms="500000", **block)),
        (500, dict(event_name="block_schedule", event="sample", reason="readable_block",
                   work_bytes=str(MIB), **block)),
        (900, dict(event_name="prefetch_finished", **common, **queue)),
        (5000, dict(event_name="request_finished", user_agent=player, method="GET", status="206",
                    elapsed="1s", outcome=outcome, cache="MISS", bytes=str(size-lo), content_length=str(size-lo),
                    content_range=f'"bytes {lo}-{size-1}/{size}"', **common))
    ]


class DeliveryTest(unittest.TestCase):
    def test_complete_range_covers_block_without_requiring_whole_file_hit(self):
        row, = measure(events(lo=MIB), Counter())
        self.assertEqual((row.position, row.block, row.ahead, row.delay, row.hit), (2, 1, 499900, 3500, False))

    def test_exclude_preexisting_get_and_head_promotion(self):
        for additional in [
                (400, dict(events()[-1][1], status="200", outcome="canceled", elapsed="100ms")),
                (300, dict(events()[0][1], song_ids='"[2 1]"')),
                (300, dict(event_name="queue_song_canceled", trace_id="trace")),
                (300, dict(events()[0][1], song_ids='"[1 2 2]"', song_count="3"))]:
            self.assertFalse(list(measure(events() + [additional], Counter())))

    def test_do_not_credit_other_sources_partial_reads_or_another_room(self):
        for log in (events(player="other"), events(outcome="canceled"), events(lo=MIB+1),
                    events(size=3*MIB), events()+[(3000, dict(event_name="queue_stopped"))],
                    events()+[(1000, events()[3][1])]):
            row, = measure(log, Counter())
            self.assertEqual(row.delay, float("inf"))

    def test_group_accounting(self):
        data = json.loads(OUTPUT.read_bytes())
        self.assertEqual([sum(values) for values in zip(*data["bySession"])],
                         [data["all"]["blocks"], data["all"]["covered"]])
        for key in ("blocks", "covered", "hits"):
            self.assertEqual(sum(g[key] for g in data["byAhead"].values()), data["all"][key])
            self.assertEqual(data["second"][key] + data["later"][key], data["all"][key])
            self.assertLessEqual(data["awayFromUpdates"][key], data["all"][key])
