"""Guard the units and pairing of the published engineering comparisons."""
import json
from io import BytesIO
from itertools import permutations
import unittest
from unittest.mock import Mock

from field import first_wave, late_by_slack
from history import ewma, transfer_cost
from ip_concurrency import (MIB, compare_rounds, forecasts, paired_choices, paired_summary,
                            prefix_ms, study, throughput_pairs, transfers)
from overlap import seconds, summarize
from trials import INDEPENDENT, OUTPUT, SCORES, summarize as paired


class EvidenceTest(unittest.TestCase):
    def test_same_control_not_extra_inputs(self):
        scores = json.loads(SCORES.read_bytes())
        original = json.loads(OUTPUT.read_bytes())
        self.assertEqual(len(scores), 12)
        self.assertEqual(sum(v["n"] for v in scores.values()), 640)
        for name, row in scores.items():
            self.assertEqual(row.keys(), {"n", "current", "single-price", "minimum", "maximum", "load0"})
            for key in ("n", "current"):
                self.assertEqual(row[key], original[name][key])

    def test_same_ip_control_and_direct_difference(self):
        data = json.loads(INDEPENDENT.read_bytes())
        for prefix, settings, inputs in (("independent/", 9, 512), ("uncapped/", 8, 448)):
            rows = [row for name, row in data.items() if name.startswith(prefix)]
            self.assertEqual(len(rows), settings)
            self.assertEqual(sum(row["n"] for row in rows), inputs)
            for row in rows:
                for metric in ("wait", "fail", "waste"):
                    for arm, ref in (("load0", "plain"), ("load", "EWMA")):
                        diff = row[arm][metric + "_vs_" + ref.lower()][0]
                        self.assertAlmostEqual(diff, row[arm][metric] - row[ref][metric], delta=.00011)
        scores = json.loads(SCORES.read_bytes())
        for scene, alias in (("stable", "independent"), ("large", "large-independent"), ("stale", "stale-independent")):
            self.assertEqual(data["independent/" + scene]["current"], scores["route/" + alias]["current"])

    def test_throughput_pairs_keep_ip_and_round(self):
        pairs = dict(throughput_pairs())
        sweep = study("multi-ip")
        ratios = [v for ip in ("ip1", "ip2", "ip3") for v in sweep["pairedRatios"][f"{ip}:12/4"]["values"]]
        self.assertEqual([b / a for a, b in pairs["30 MiB 4->12"]], ratios)
        self.assertEqual([a for a, _ in pairs["30 MiB long->12"]],
                         sweep["arms"]["long-ip1"]["mibPerSec"]["values"])
        self.assertEqual([b > a for a, b in pairs["96 MiB 12->16"]], [False, True, True, True, False])

    def test_prefix_waits_for_gaps_and_ignores_later_offsets(self):
        arm = {"requests": [dict(offset=MIB, startMS=1, elapsedMS=3),
                            dict(offset=2*MIB, startMS=3, elapsedMS=50),
                            dict(offset=0, startMS=2, elapsedMS=7)]}
        self.assertEqual(prefix_ms(arm, 2), 9)

    def test_fixed_ip_pairs_and_body_overlap(self):
        def block(offset, start, first):
            return dict(offset=offset, length=MIB, bytes=MIB, hashes=["ok"], remote="192.0.2.1:80",
                        startMS=start, firstBodyMS=first, elapsedMS=4, status=206, reused=True)
        arm = dict(ok=True, peakRequests=2, concurrency=2, mibPerSec=1,
                   requests=[block(MIB, 2, 2), block(0, 0, 1)])
        a, b = transfers(arm, 2, ["192.0.2.1"], ["ok", "ok"], 1)
        # Both requests overlap for two units. The response bodies never overlap.
        self.assertEqual((a.active, b.active, a.reading, b.reading), (1.5, 1.5, 1, 1))
        summary = compare_rounds([[(a, b)]])
        self.assertEqual(summary["median"], [1, 1.5])
        self.assertEqual(summary["elapsedMS"], [[4, 4], [4, 4]])
        with self.assertRaises(ValueError):
            compare_rounds([[(a, b._replace(ip="192.0.2.2"))]])
        with self.assertRaises(ValueError):
            transfers(arm, 2, ["192.0.2.1"], ["bad", "ok"], 1)

    def test_strictly_prior_and_solo_transfers(self):
        def row(start, end):
            return start, end, "a", False, True, end - start
        rows = [row(0, 1), row(2, 5), row(4, 6), row(5, 6), row(6.5, 9), row(7, 8)]
        result = list(forecasts(rows, {"busy": 0}))
        # At 5 the preceding transfer has just ended. It counts as neither active nor prior.
        self.assertEqual([(v.peers, v.prior, v.solo) for v in result], [(1, 1, 1), (1, 1, 1), (1, 1.5, 1)])
        self.assertEqual(list(forecasts([row(0, 1), row(3, 4), row(3, 5)], {"busy": 0})), [])

    def test_disjoint_pairs_freeze_history_before_first_start(self):
        rows = [(0, 1, "a", False, True, 1), (0, 1.5, "b", False, True, 1.5),
                (3, 7, "a", False, True, 4), (4, 4.125, "a", False, True, .125),
                (4.2, 5.2, "b", False, True, 1), (4.24, 6.24, "a", False, True, 2)]
        # Learning the fast completion at 4.125 would reverse the multiplied choice.
        pairs = list(paired_choices(rows, .25))
        self.assertEqual(pairs, [(rows[3], rows[4], True)])
        self.assertEqual(paired_summary(pairs)["plainFaster"], 1)
        rows[3] = (4, 4.125, "a", True, False, .125)
        result = paired_summary(list(paired_choices(rows, .25)))
        self.assertEqual((result["full"], result["failures"], result["trialMs"]), (0, [1, 0], [30000, 1000]))
        rows[3] = (4, 4.125, "a", False, False, .125)
        self.assertEqual(paired_summary(list(paired_choices(rows, .25)))["scored"], 0)

    def test_history_sources_match_days(self):
        history = json.loads((OUTPUT.parent / "history.json").read_bytes())
        a, b = history["daily"], history["downloadsOnly"]
        self.assertEqual([p["day"] for p in a["pairs"]], [p["day"] for p in b["pairs"]])
        for x, y in zip(a["pairs"], b["pairs"]):
            self.assertLessEqual(y["common"], x["common"])
            self.assertLessEqual(y["retained"], y["observed"])
        for key in ("paths", "successes"):
            self.assertLessEqual(b["last_day"][key], a["last_day"][key])

    def test_historical_cost_and_retry(self):
        self.assertEqual(ewma([(3, 6), (1, 2), (2, 4)]), 4.5)
        row = {"Round": 1, "MS": [[-1900, 350], [120], [-10, -21]]}
        self.assertEqual(list(transfer_cost(row)), [(250, 2000, 2250, 1, 0),
                                                    (120, 0, 120, 0, 0),
                                                    (30000, 2000, 31, 1, 1)])

    def test_history_reuse_is_paired_and_balanced(self):
        data = json.loads((OUTPUT.parent / "history.json").read_text())
        rows = data["transfers"]
        self.assertCountEqual([(r["Panel"], r["Round"], r["Arm"]) for r in rows],
                              [(p, n, a) for p in range(2) for n in range(4) for a in ("load", "current")])
        for p in range(2):
            for phase in (0, 1):
                first = [r["Arm"] for r in rows[::2] if r["Panel"] == p and r["Round"]%2 == phase]
                self.assertCountEqual(first, ["current", "load"])
        profile = data["daily"]["last_day"]
        self.assertEqual(profile["matching_recent"], 1)
        for r in rows:
            self.assertEqual(r["Paths"], profile["paths"])
            self.assertEqual(len(r["MS"]), 8)
            if r["Arm"] == "current":
                self.assertEqual(r["PriorMS"], [profile["recent_ms"]]*8)
        self.assertCountEqual([(r["day"], r["slack"]) for r in data["next"]],
                              [(p["day"], s) for p in data["daily"]["pairs"] for s in (0, 2)])

    def test_deadlines_restart_in_each_burst(self):
        self.assertEqual(late_by_slack([[50, 3000, 60], [20, 1500, 0]]),
                         [[50, 60, 20, 30000], [1000, 0]])

    def test_balanced_field_order_and_eligibility(self):
        data = json.loads((OUTPUT.parent / "field.json").read_text())
        orders = []
        for batch in data["transfers"]:
            eligible = {i for i, ms in enumerate(batch["calibration"]) if ms}
            for row in batch["rows"]:
                self.assertTrue(set(row["slots"]) <= eligible)
                self.assertEqual(len(row["slots"]), len(row["ms"]))
                self.assertEqual(len(row["ms"]), len(eligible))
            for i in range(2):
                orders.append(tuple(r["arm"] for r in batch["rows"] if r["round"] == i))
        self.assertCountEqual(orders, permutations(["current", "load", "EWMA"]))

    def test_first_wave(self):
        # Four of eight paths selected uniformly. Half of first waves
        # include the single fastest response.
        target = [1, 2, 2, 2, 2, 2, 2, None]
        self.assertAlmostEqual(first_wave([4]*8, target, True), 1.5)
        self.assertAlmostEqual(first_wave([4]*8, target, False), 1.5)

    def test_overlap_across_rotation_not_sessions(self):
        def attempt(end, duration, session="a"):
            return (f"2026-01-01T00:00:{end:02}Z session_id={session} host=example.test "
                    f"event_name=resource_route_attempt source=download ip=192.0.2.1 "
                    f"bytes=1048576 network_failure=false duration={duration}s\n").encode()

        root = Mock()
        files = [Mock(), Mock()]
        root.glob.return_value = files
        files[0].name, files[1].name = "b.log", "a.log.1"
        files[0].open.return_value = BytesIO(attempt(6, 3) + attempt(6, 4, "b"))
        files[1].open.return_value = BytesIO(attempt(4, 4) + b" event_name=block_initial_route candidates=8\n")
        stats = summarize(root)
        self.assertEqual(stats["counts"]["same_ip"], 1)
        self.assertEqual(stats["pairs"]["median_ms"], -1000)
        self.assertAlmostEqual(seconds("1m2.3s"), 62.3)
        self.assertAlmostEqual(seconds("750µs"), .00075)

    def test_pair_by_seed_not_output_order(self):
        def row(x):
            return {"Metrics": {"wait": x}, "Delivered": [x]}
        data = {"current": {1: row(1), 2: row(3)}, "other": {2: row(5), 1: row(3)},
                "ranked": {2: row(2), 1: row(1)}}
        self.assertEqual(paired(data)["other"]["wait_delta"], [2, 2, 2])
        self.assertEqual(paired(data)["ranked"]["wait_equal"], 1)
        del data["other"][1]
        with self.assertRaises(ValueError):
            paired(data)

    def test_shared_downstream_capacity(self):
        data = json.loads(OUTPUT.read_text())
        # Even the fastest draw needs at most 9*1.1 + 1.3 MiB/s with
        # eight peers, or 16*1.1 + 1.3 MiB/s with fifteen peers.
        for mode in ("normal", "trickle", "stall"):
            free = data[f"race/100Mbps-8-{mode}"]
            self.assertEqual(free, data[f"race/200Mbps-8-{mode}"])
            for arm in ("current", "delay", "serial"):
                self.assertEqual(free[arm]["limited"], 0)
                self.assertEqual(data[f"race/200Mbps-15-{mode}"][arm]["limited"], 0)
                self.assertGreater(data[f"race/50Mbps-15-{mode}"][arm]["limited"], 0)

    def test_published_accounting(self):
        data = json.loads(OUTPUT.read_text())
        self.assertEqual(data["probe/none"]["uniform"]["wait_delta"], [0, 0, 0])
        for name, scene in data.items():
            for arm, v in scene.items():
                if arm == "n":
                    continue
                self.assertGreaterEqual(v["wait"], 0)
                if name.startswith("queue/"):
                    self.assertAlmostEqual(v["prefetch"], v["used"] + v["unused"], places=3)
                    self.assertLessEqual(v["peak"], 17 if name.endswith("-limit16") else 5)
                elif name.startswith("route/"):
                    self.assertAlmostEqual(v["wait"], (v["ahead"]+v["urgent"])/2, places=3)
                elif name.startswith("race/") and v["fail"] == 0:
                    self.assertAlmostEqual(v["wait"], v["first"]+v["follow"], places=3)
        http = json.loads((OUTPUT.parent / "loopback.json").read_text())
        for rows in (http["rows"], http["repeat"]):
            self.assertEqual({tuple(row[:3]) for row in rows},
                             {(b, seed, arm) for b in [True, False] for seed in range(6001, 6013)
                              for arm in ("current", "EWMA", "load")})
            self.assertEqual(len(rows), 72)
