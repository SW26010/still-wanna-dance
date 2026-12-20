import unittest
from io import BytesIO
from unittest.mock import Mock

from gateway import summarize


class RequestOutcomeTest(unittest.TestCase):
    def test_partial_responses_do_not_stop_extraction(self):
        log = Mock()
        request = b" event_name=request_finished method=GET content_length=500 "
        log.open.return_value = BytesIO(
            request + b"status=200 bytes=0 outcome=aborted\n" +
            request + b"status=206 bytes=75 outcome=incomplete\n" +
            request + b"status=206 bytes=500 outcome=completed\n")
        result = summarize([log])
        self.assertEqual(result["get"], {"200_aborted": 1, "206_incomplete": 1, "206_completed": 1})
        self.assertEqual(result["totals"]["length_mismatch"], 0)

    def test_unknown_outcome_is_rejected(self):
        log = Mock()
        log.open.return_value = BytesIO(b" event_name=request_finished method=GET status=200 outcome=unknown\n")
        with self.assertRaisesRegex(ValueError, "unknown outcome"):
            summarize([log])


class HandoffTest(unittest.TestCase):
    def test_race_uses_recent_schedule_in_same_service_and_file(self):
        def event(second, service, kind):
            return (f"2026-01-01T00:00:{second:02}Z session_id=s service_id={service} "
                    f"event_name={kind} \n").encode()

        start = event(2, "a", "block_race_started")
        files = [Mock(), Mock()]
        files[0].open.return_value = BytesIO(
            event(0, "a", "block_schedule active=3") + start +
            event(1, "a", "block_schedule active=16") +
            event(2, "b", "block_schedule active=1") + start)
        files[1].open.return_value = BytesIO(start + event(3, "a", "request_finished method=HEAD"))
        result = summarize(files)
        self.assertEqual(result["totals"]["block_race_started"], 3)
        self.assertEqual(result["race_services"], 1)
        self.assertEqual(result["active_before_race"], {"16": 1})

    def test_next_request_and_file_boundary(self):
        header = b" session_id=a service_id=b resource_key=c event_name="
        exit_event = (header + b"block_demand_handoff reason=source_gone from=GET "
                      b"first_block=1 last_block=2 withdrawn_at=2026-01-01T00:00:00Z "
                      b"lease_until=2026-01-01T00:00:02Z\n")
        request = header + b"playback_timing arrived_at=2026-01-01T00:00:02Z range_start="
        inside = request + b"1048576\n"
        outside = request + b"2097152\n"
        end = (header + b"request_finished method=GET status=206 bytes=500 "
               b"content_length=500 outcome=completed\n")
        files = [Mock(), Mock()]
        files[0].open.return_value = BytesIO(exit_event * 2 + inside + exit_event + outside + inside + exit_event)
        files[1].open.return_value = BytesIO(inside + end)
        result = summarize(files)
        self.assertEqual(result["gaps"]["GET"], dict(to_2s=1, outside_span=1, superseded=1, unmatched=1))
        self.assertEqual(result["get"], {"206_completed": 1})
