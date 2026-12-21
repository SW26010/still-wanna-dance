"""Timing, accounting and pairing checks for the offline prefetch study."""
from collections import Counter
import json
from pathlib import Path
import tempfile
import unittest

import media_timing
from window import MIB, OUTPUT, Departure, compare, match, rooms, schedule, segments, simulate, transfers


class WindowStudyTest(unittest.TestCase):
    def test_log_boundaries_and_matching(self):
        # A start in the next room must not qualify a removal in this one.
        records = [
            '[VideoQueueManager] syncedQueuedInfoJson = [{"songId": 1}]',
            '[VideoQueueManager] queue info serialized: []',
            '[Behaviour] OnLeftRoom',
            'USharpVideo (WannaDance) Started video: /Songs/play?id=1',
        ]
        counts = Counter()
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "test.txt"
            path.write_text("".join(f"2026.12.20 10:00:0{i} {s}\n" for i, s in enumerate(records)))
            for events in rooms(path, counts):
                self.assertEqual(match(events, counts)[1], [])
        self.assertEqual(counts, {"queueFiles": 1, "snapshots": 2, "unmatched": 1, "stillQueued": 0})

    def test_inclusive_start_limits_and_repeat_queue(self):
        events = [(0, "queue", (1, 2, 3, 4)), (8, "start", 1), (9, "queue", (1, 2, 3, 4)),
                  (10, "queue", ()), (40, "start", 2), (41, "start", 3)]
        history, plays = match(events, Counter())
        self.assertEqual(len(history), 2)
        self.assertEqual(plays, [Departure(10, 1, 0, 8, 1), Departure(10, 2, 0, 40, 1)])

    def test_schedule_uses_media_time_and_unknown_positions(self):
        p = Departure(0, 1, 0, 0, 0)
        durations = {1: 215, 2: 215, 3: 215}
        self.assertEqual(schedule(p, (2, 3), 0, durations, durations),
                         [(1, 0, 0), (2, 225, 1), (3, 450, 2)])
        self.assertEqual(schedule(p, (-1, 2, 2, 3), 0, durations, durations),
                         [(1, 0, 0), (2, 445, 2), (3, 895, 4)])

    def test_single_block_enters_exactly_on_time(self):
        # Current ends at second 4, next starts at 14. Only the tick at t=3 is eligible.
        p, r = Departure(0, 1, 0, 0, 0), Departure(4, 2, 0, 4, 1)
        run = [(p, r, [(0, (2,))], False)]
        durations, sizes = {1: 4, 2: 2}, {1: 1, 2: 2}
        at_edge = simulate(run, durations, sizes, 8.388608, 11, warm=True)
        outside = simulate(run, durations, sizes, 8.388608, 10, warm=True)
        self.assertEqual(at_edge, ([(True, False, False, False, False)], 1, 0, 0))
        self.assertEqual(outside[1:], (0, 0, 0))

    def test_indexed_admission_and_common_scoring(self):
        p, r = Departure(0, 1, 0, 0, 0), Departure(4, 2, 0, 4, 1)
        run = [(p, r, [(0, (2,))], False)]
        durations, sizes = {1: 4, 2: 20}, {1: 1, 2: 1.5}
        # At the last tick, exactly two seconds of the next song are in range.
        # Its second block enters only under indexed admission.
        pts = {1: [0], 2: [0, 2]}
        row = media_timing.compare([run], durations, sizes, pts, 8.388608, 13)
        self.assertEqual(row["first"], [1, 0, 0])
        self.assertEqual(row["10s"], [0, 0, 1])
        self.assertEqual(row["full"], [0, 0, 1])
        self.assertEqual(row["behind"], [0, 0, 0])
        self.assertEqual(row["handoffsWithDifferentBytes"], 1)
        # A sample starting at exactly 10 s is outside the first 10 s.
        pts[2] = [0, 10]
        row = media_timing.compare([run], durations, sizes, pts, 8.388608, 13)
        self.assertEqual(row["10s"], [1, 0, 0])
        self.assertEqual(row["20s"], [0, 0, 0])

    def test_indexed_lag_uses_complete_blocks(self):
        p, r = Departure(0, 1, 0, 0, 0), Departure(4, 2, 0, 4, 1)
        args = [(p, r, [(0, ())], False)], {1: 4}, {1: 2}, 8.388608, 500
        self.assertEqual(transfers(*args, score_by={1: [0, 1]})[0], [(0, False)])
        self.assertEqual(transfers(*args, score_by={1: [0, .99]})[0], [(0, True)])

    def test_prefix_difference_counts_departures_not_distinct_songs(self):
        durations = {1: 40, 2: 30, 3: 15}
        sizes = {1: 2, 2: 2, 3: 1.5}
        pts = {1: [0, 19], 2: [0, 20], 3: [0, 4]}
        counts = media_timing.prefix_counts([1, 1, 2, 3], durations, sizes, pts)
        self.assertEqual(counts, {"linearTooFew": 2, "same": 1, "linearTooMany": 1})

    def test_require_every_schedulable_song_and_ordered_index(self):
        p, r = Departure(0, 1, 0, 0, 0), Departure(4, 2, 0, 4, 1)
        run = [(p, r, [(0, (2, -1, 3))], False)]
        songs, pts = {1: 4, 2: 4, 3: 4}, {1: [0], 2: [0]}
        self.assertFalse(media_timing.complete(run, songs, songs, pts))
        self.assertTrue(media_timing.complete(run, songs, songs, {**pts, 3: [0]}))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "part-0.jsonl"
            entry = dict(key="test", bytes=3 * MIB, catalogSeconds=4, progressive=True,
                         blocks=[[.02], [0], [2]])
            path.write_text(json.dumps(entry))
            media, counts = media_timing.indexes(path.parent)
            self.assertEqual(media["test"][2], [0, 0, 2])
            self.assertEqual(counts["strictAfterFirst"], 1)
            entry["blocks"] = [[0], [2], [1]]
            path.write_text(json.dumps(entry))
            with self.assertRaisesRegex(ValueError, "not ordered"):
                media_timing.indexes(path.parent)

    def test_head_change_removals_and_end_of_segment(self):
        history = [(0, (2, 3, 4)), (3, (3, 4)), (5, (4,))]
        plays = [Departure(0, 1, 0, 0, 0), Departure(5, 3, 0, 5, 2)]
        durations = {1: 5, 2: 4, 3: 5, 4: 4}
        sizes = {1: 1, 2: 1, 3: 3, 4: 1}
        runs = list(segments(history, plays, durations, sizes))
        regular, head = compare(runs, durations, sizes, 8.388608, [500], True)
        self.assertEqual((regular["full"], regular["promotedFull"], head["fullOnlyDefault"]), (1, 1, 1))
        self.assertEqual((regular["removedMiB"], regular["pendingMiB"], regular["downloadedMiB"]), (1, 1, 5))
        self.assertEqual((head["removedMiB"], head["pendingMiB"], head["downloadedMiB"]), (1, 0, 3))

    def test_reject_discontinuities_and_count_lag_once(self):
        times = [0, 8, 16, 24, 90]
        history = [(t, (i + 2,)) for i, t in enumerate(times)]
        plays = [Departure(t, i + 1, 0, t, i) for i, t in enumerate(times)]
        sizes = {i: 20 for i in range(1, 6)}
        durations = {i: 8 for i in sizes}
        run, = segments(history, plays, durations, sizes)
        results, *_ = simulate(run, durations, sizes, 1, 500)
        self.assertEqual([r[-1] for r in results], [False, True, True])

    def test_archived_pairs_and_denominators(self):
        data = json.loads(OUTPUT.read_bytes())
        counts = data["counts"]
        self.assertEqual(counts["handoffs"] - counts["segments"], counts["playedInterior"])
        controls = {(r["mbps"], r["warm"]): r for r in data["rows"] if r["seconds"] == 500 and not r["headOnly"]}
        for r in data["rows"]:
            control = controls[r["mbps"], r["warm"]]
            self.assertEqual(r["full"] - control["full"], r["fullOnlyHere"] - r["fullOnlyDefault"])
            self.assertLessEqual(r["segmentsChanged"], r["fullOnlyHere"] + r["fullOnlyDefault"])
            self.assertLessEqual(r["full"], r["first"])
            self.assertLessEqual(r["first"], counts["handoffs"])
            self.assertLessEqual(r["longFull"], counts["long"])
            self.assertLessEqual(r["promotedFull"], counts["promoted"])
            self.assertLessEqual(r["behind"], counts["playedInterior"])
            self.assertLessEqual(r["removedMiB"] + r["pendingMiB"], r["downloadedMiB"])

    def test_indexed_archive_pairs_and_denominators(self):
        data = json.loads(media_timing.OUTPUT.read_bytes())
        cohort = data["cohort"]
        n = cohort["handoffs"]
        self.assertEqual(sum(cohort["blocksFor20s"].values()), n)
        self.assertEqual(n - cohort["segments"], cohort["playedInterior"])
        self.assertEqual(data["columns"], ["linear", "onlyLinear", "onlyIndexed"])
        for row in data["rows"]:
            for metric in ("first", "10s", "20s", "30s", "full", "behind"):
                linear, lost, gained = row[metric]
                total = cohort["playedInterior"] if metric == "behind" else n
                self.assertTrue(0 <= lost <= linear <= total)
                self.assertTrue(0 <= gained <= total - linear)
                if metric != "behind":
                    self.assertLessEqual(lost + gained, row["handoffsWithDifferentBytes"])
