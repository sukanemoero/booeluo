"""Synthetic, offline tests. Run with python3 -m unittest discover -s scripts."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location("report", Path(__file__).with_name("ai-efficiency-report.py"))
report = importlib.util.module_from_spec(spec)
spec.loader.exec_module(report)


class ReportTests(unittest.TestCase):
    def test_paired_cost_limit_and_deferrals(self):
        data = {"format": "booeluo.diagnostics.v2", "profiles": [{"profile_id": "test", "max_tokens": 65536}],
                "images": [{"jobs": [{"job_id": "j", "plan_version": "p2-semantic-v6", "elapsed_ms": 2000,
                     "steps": [{"id": "s", "name": "vision", "profile_id": "test", "state": "succeeded",
                                "attempt": 3, "attempts_used": 1, "capacity_deferrals": 2, "step_elapsed_ms": 1500}],
                     "provider_requests": [{"request_id": "r", "step_id": "s", "attempt": 3, "request_class": "vision.image_json",
                                "profile_id": "test", "state": "succeeded", "usage": {"completion_tokens": 9000},
                                "result_summary": {"finish_reason": "stop"}, "duration_ms": 500,
                                "cost_status": "reported", "reserved_usd": "0.02", "cost_usd": "0.001"}]}]}],
                "unbound_provider_requests": [{"request_id": "r2", "request_class": "vision.image_json", "profile_id": "test",
                                                "state": "unknown", "cost_status": "unknown", "reserved_usd": "0.03"}]}
        got = report.build_report(data, 8192)
        group = got["request_groups"][0]
        self.assertEqual(got["request_count"], 2)
        self.assertEqual(group["paired_reported_cost"]["samples"], 1)
        self.assertEqual(group["paired_reported_cost"]["reserved_to_actual_ratio"], "20.000")
        self.assertEqual(group["profile_max_tokens_observed"], [65536])
        self.assertEqual(group["candidate_cap"]["historical_outputs_above_cap"], 1)
        self.assertEqual(got["step_groups"][0]["capacity_deferrals"], 2)
        self.assertEqual(got["step_groups"][0]["non_provider_elapsed_ms"]["p50"], 1000)
        data["unbound_provider_requests"][0]["request_id"] = "r"
        with self.assertRaises(ValueError):
            report.build_report(data)

    def test_empty_and_invalid(self):
        got = report.build_report({"format": "booeluo.diagnostics.v2"})
        self.assertEqual(got["request_count"], 0)
        self.assertEqual(got["request_groups"], [])
        with self.assertRaises(ValueError):
            report.build_report({"format": "other"})
        with self.assertRaises(ValueError):
            report.build_report({"format": "booeluo.diagnostics.v2"}, 0)


if __name__ == "__main__":
    unittest.main()
