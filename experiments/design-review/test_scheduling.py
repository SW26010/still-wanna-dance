import unittest

from scheduling import MIB, at_limit, playback_ranges, prefixes, service_times, time_matrix


class SchedulingTest(unittest.TestCase):
    def test_playback_ranges_count_delivered_bytes_at_the_api(self):
        hit = dict(event_name="request_finished", service_id="gateway", request_id="1",
                   host="api.udon.dance", path="/Api/Songs/play", method="GET", status="206",
                   outcome="completed", cache="HIT", content_range='"bytes 2-5/8"', bytes="4",
                   content_length="4", user_agent='"NSPlayer/12.00"', elapsed="1s")
        miss = dict(hit, request_id="2", cache="MISS")

        def measure(*requests):
            return playback_ranges({"session": list(enumerate(requests))})

        self.assertEqual(measure(hit, miss, dict(hit, outcome="canceled"),
                                 dict(hit, status="304"), dict(hit, host="other.example"),
                                 dict(hit, path="/media/preview"), dict(hit, user_agent="browser")),
                         dict(completed=2, hits=1, hitBytes=4, hitNonzero=1))
        for invalid in (dict(hit, bytes="3"), dict(hit, content_length="5"),
                        dict(hit, content_range='"bytes 2-5/5"')):
            self.assertEqual(measure(invalid)["completed"], 0)
        with self.assertRaises(ValueError):
            measure(hit, hit)

    def test_readable_time_excludes_cleanup_even_when_an_old_slot_finishes_first(self):
        key = f"new/{40*MIB}/1"
        start = dict(event="started", block_key=key, active="16", work_bytes=str(MIB))
        sample = dict(start, event="sample", reason="readable_block", block_time_ms="3000")
        events = [(0, start), (5000, dict(event="finished", block_key="old")),
                  (20000, sample), (20001, dict(start, event="finished"))]
        self.assertEqual(at_limit(events, 0, {"old"}), ["readable", 3000, 5000])
        self.assertEqual(list(service_times(events)), [(("new", str(40*MIB)), (0, 1, 3000))])

    def test_standard_service_times_require_a_matched_start_at_16(self):
        def event(t, kind, block=7, active=16, size=MIB, ready=0):
            return t, dict(block_key=f"r/{40*MIB}/{block}", event=kind, active=str(active),
                           reason="readable_block", work_bytes=str(size), block_time_ms=str(ready))

        jobs = [event(0, "sample"), event(1, "started", active=15), event(3, "sample"),
                event(4, "started"), event(5, "retired"), event(7, "sample"),
                event(8, "started", size=200), event(9, "sample", size=200),
                event(10, "started"), event(11, "started", 8),
                event(17, "sample", 8, ready=6), event(21, "sample", ready=11), event(22, "sample")]
        self.assertEqual(list(service_times(jobs)), [
            (("r", str(40*MIB)), (11, 8, 6)), (("r", str(40*MIB)), (10, 7, 11))])

    def test_timing_rows_are_ordered_by_start_with_distinct_blocks(self):
        group = [(n, n, 100-n) for n in reversed(range(33))]
        data = time_matrix([group, group[1:20]])
        self.assertEqual((data["full"], data["groups"]), (52, 2))
        self.assertEqual(data["samplesMs"], [list(range(100, 68, -1))])
        with self.assertRaises(ValueError):
            time_matrix([group + [group[-1]]])

    def test_prefix_stops_at_second_demand_or_end(self):
        def span(hi, *kinds):
            clock = dict(service_id="s", resource_key="r", event_name="playback_timing",
                         range_start=str(2*MIB+1), range_end=str(hi), media_bytes=str(20*MIB))
            rows = [(0, clock)]
            for i, kind in enumerate(kinds, 1):
                if isinstance(kind, int):
                    e = dict(service_id="s", event_name="block_schedule", event="started",
                             block_key=f"r/{20*MIB}/{kind}", work_bytes=str(MIB))
                else:
                    e = dict(clock, event_name=kind, method="GET")
                rows.append((i, e))
            return list(prefixes(rows))

        self.assertEqual(span(17*MIB, 2), [])
        self.assertEqual(span(17*MIB+1, 2, 4), [(2, [2, 4])])
        self.assertEqual(span(18*MIB, "request_finished"), [(2, [])])
        for end in ("prefetch_started", "playback_timing", "request_finished"):
            self.assertEqual(span(18*MIB, 2, 3, end, 4), [(2, [2, 3])])

    def test_first_release_is_specific_to_already_running_blocks(self):
        def job(t, key, event):
            return t, dict(block_key=key, event=event, reason="readable_block", work_bytes=str(MIB),
                           block_time_ms="3")

        events = [job(10, "new", "started"), job(11, "other", "finished"),
                  job(12, "old", "sample"), job(13, "new", "sample"),
                  job(14, "new", "finished"), job(20, "old", "finished")]
        self.assertEqual(at_limit(events, 0, {"old"}), ["readable", 3, 10])
        with self.assertRaises(ValueError):
            at_limit(events[:-1], 0, {"old"})
        with self.assertRaises(ValueError):
            at_limit(events[:2] + [job(12, "old", "retired")] + events[3:], 0, {"old"})
