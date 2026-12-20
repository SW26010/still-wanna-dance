from contextlib import redirect_stdout
from io import StringIO
import json
import unittest

from cold import DATA, evaluate, extract, report


class ColdReplayTest(unittest.TestCase):
    def setUp(self):
        # Each arm faces the same measured timeout, then a one-second alternate.
        self.row = [0, [1, 0], True, [500000, 600000], [0, 1],
                    [[1000, -30000, 2048, 1, 250000, 750000, 1000000, 0],
                     [1050, 1000, 0, -1, 750000, 250000, 0, 1000000]]]

    def test_cap_applies_per_path_before_weighting(self):
        late, elapsed, retry, waste = evaluate(self.row, 0)
        self.assertEqual(late, [8250, 1000, 30000, 15500, 15500, 30000])
        self.assertEqual(elapsed, [8500, 1000, 31000, 16000, 16000, 31000])
        self.assertEqual(retry[0], 25)
        self.assertEqual(waste[0], .5)
        self.assertEqual(evaluate(self.row, 2000)[0], [21750, 29000, 29000, 14500, 14500, 0])

    def test_missing_retry_or_wrong_mass_is_rejected(self):
        for index, value in ((3, 0), (3, -1), (4, 200000)):
            cell = self.row[-1][0]
            old, cell[index] = cell[index], value
            with self.assertRaises(ValueError):
                evaluate(self.row, 0)
            cell[index] = old

    def test_log_keeps_paired_slots_and_counts_singletons(self):
        lines = ["go:1: BATCH a", "go:2: COLD [2]", "go:3: COLD [1]", "go:4: BATCH a", "go:5: SINGLE"]
        self.assertEqual(extract(lines), {"a": {"single": 1, "blocks": [[1], [2]]}})

    def test_report_distinguishes_full_and_timeout_only_omissions(self):
        with redirect_stdout(StringIO()) as output:
            report(json.loads((DATA / "cold.json").read_bytes()))
        for denominator in ("156/157 comparable blocks", "4/5 timeout blocks"):
            self.assertEqual(output.getvalue().count(denominator), 2)  # Both slack values.
