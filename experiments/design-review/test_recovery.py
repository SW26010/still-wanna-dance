import unittest
from collections import defaultdict

from recovery import Join, fixed_order, group, replay_case


def attempt(start, end, ip, status):
    return dict(start=start, end=end, host="h", ip=ip, failed=status == -1,
                full=status == 1, bytes="1048576" if status == 1 else "0")


class RecoveryTest(unittest.TestCase):
    def setUp(self):
        self.event = dict(host="h", ip="a")
        self.launches = defaultdict(list, {("h", "a"): [(0, self.event)]})
        self.first = attempt(-.05, 5000, "a", -1)
        self.second = attempt(5001, 6000, "b", 1)

    def join(self, *others, samples=None):
        return Join(sorted([self.first, self.second, *others], key=lambda a: a["end"]),
                    self.launches, [(6001, "job")] if samples is None else samples)

    def test_dispatch_in_both_directions(self):
        self.assertIs(self.join().first(0, self.event, 10), self.first)
        self.assertIsNone(self.join(attempt(1, 4000, "a", 1)).first(0, self.event, 10))
        self.launches["h", "a"].append((0, self.event.copy()))
        self.assertIsNone(self.join().first(0, self.event, 10))

    def test_only_one_unclaimed_successor(self):
        self.assertEqual(self.join().serial(self.first, 6001, 10), [self.first, self.second])
        for other in (attempt(5003, 7000, "x", 1), attempt(1, 4999, "x", -1),
                      attempt(0, 5999, "x", 1)):
            self.assertIsNone(self.join(other).serial(self.first, 6001, 10))
        self.assertIsNone(self.join(samples=[(6001, "job"), (6002, "other")]).serial(self.first, 6001, 10))
        self.launches["h", "b"].append((5000, {}))
        self.assertIsNone(self.join().serial(self.first, 6001, 10))

    def test_neutral_needs_same_job_retry(self):
        self.first["end"] = 4000
        neutral = attempt(4001, 5000, "c", 0)
        join = self.join(neutral)
        self.assertIsNone(join.serial(self.first, 6001, 10))
        self.assertIsNone(join.serial(self.first, 6001, 10, 4980))
        self.assertEqual(join.serial(self.first, 6001, 10, 5000), [self.first, neutral, self.second])

    def test_reused_block_cannot_supply_previous_sample(self):
        def schedule(t, kind, service="s"):
            return t, dict(event_name="block_schedule", event=kind, service_id=service, block_key="r/42/0")

        first = (2, dict(self.event, event_name="block_initial_route", resource_key="r", block="0"))
        events = [schedule(1, "started"), first, schedule(3, "retired"), schedule(4, "started"),
                  schedule(5, "sample", "other"), schedule(6, "started"), schedule(7, "sample")]
        jobs, *_ = group(reversed(events))
        self.assertEqual([j.get("sample") for j in jobs], [None, None, 7])

    def test_prefix_cut_and_fixed_order(self):
        trace = dict(attempts=[[0, 30, -1], [31, 32, 0], [33, 37, 1]], retry_ms=32, ready_ms=38)
        self.assertIsNone(replay_case(trace, 2))
        self.assertEqual(replay_case(trace, 3), 38)
        with self.assertRaises(ValueError):
            replay_case(dict(trace, retry_ms=None), 3)
        cells = [[[1, -1], [.5, 0], [.8, -1]], [[2, -1], [1, -1], [3, 0]], [[1, 0]]*3]
        self.assertEqual(fixed_order({"cells": cells}), [2, None])
