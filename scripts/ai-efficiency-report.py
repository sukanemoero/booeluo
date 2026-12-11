#!/usr/bin/env python3
"""Read a booeluo.diagnostics.v2 export locally; never send or mutate data."""
import argparse
from collections import Counter, defaultdict
from decimal import Decimal, InvalidOperation
import json
import math
from pathlib import Path


CHAT_CLASSES = {"vision.image_json", "vision.content_rating", "detection.image_json", "comparison.two_images_json"}
KNOWN_FINISH = {"stop", "length", "content_filter", "tool_calls", "error", "other"}


def integer(value):
    return value if type(value) is int and value >= 0 else None


def amount(value):
    if value is None or isinstance(value, bool):
        return None
    try:
        n = Decimal(str(value))
    except (InvalidOperation, ValueError):
        return None
    return n if n.is_finite() and n >= 0 else None


def distribution(values):
    values = sorted(values)
    if not values:
        return {"samples": 0, "p50": None, "p95": None, "max": None}
    return {"samples": len(values), "p50": values[math.ceil(len(values) * .5)-1],
            "p95": values[math.ceil(len(values) * .95)-1], "max": values[-1]}


def request_group(rows, profiles, candidate_cap):
    paired = []
    tokens, times, limits, completed_tokens = [], [], [], []
    finishes = Counter()
    states = Counter()
    rating_details = Counter()
    for r in rows:
        states[r.get("state") or "unrecorded"] += 1
        summary = r.get("result_summary") or {}
        usage = r.get("usage") or {}
        finish = summary.get("finish_reason")
        finishes[finish if finish in KNOWN_FINISH else "unrecorded"] += 1
        duration = integer(r.get("duration_ms"))
        if duration is not None:
            times.append(duration)
        completion = integer(usage.get("completion_tokens"))
        if completion is not None:
            tokens.append(completion)
        limit = integer((r.get("input_summary") or {}).get("profile_max_tokens"))
        if limit is None:
            limit = integer(profiles.get(r.get("profile_id"), {}).get("max_tokens"))
        if limit and r.get("request_class") in CHAT_CLASSES:
            limits.append(limit)
        if r.get("state") == "succeeded" and finish == "stop" and completion is not None:
            completed_tokens.append(completion)
        # Estimated/unknown costs are not measurements of actual billing.
        cost, reserved = amount(r.get("cost_usd")), amount(r.get("reserved_usd"))
        if r.get("cost_status") == "reported" and cost is not None and reserved is not None:
            paired.append((reserved, cost))
        if r.get("request_class") == "vision.content_rating":
            rating_details[summary.get("detail_reason") or "unrecorded"] += 1
    reserve_total = sum((p[0] for p in paired), Decimal(0))
    cost_total = sum((p[1] for p in paired), Decimal(0))
    return {"requests": len(rows), "states": dict(states), "finish_reasons": dict(finishes),
            "detail_reasons": dict(rating_details), "duration_ms": distribution(times),
            "completion_tokens": distribution(tokens), "profile_max_tokens_observed": sorted(set(limits)),
            "candidate_cap": {"tokens": candidate_cap, "completed_with_recorded_usage": len(completed_tokens),
                              "historical_outputs_above_cap": sum(t > candidate_cap for t in completed_tokens)},
            "paired_reported_cost": {"samples": len(paired), "reserved_usd": str(reserve_total),
                                     "actual_usd": str(cost_total),
                                     "reserved_to_actual_ratio": str(round(reserve_total / cost_total, 3)) if cost_total > 0 else None}}


def build_report(data, candidate_cap=8192):
    if data.get("format") != "booeluo.diagnostics.v2":
        raise ValueError("expected booeluo.diagnostics.v2")
    if type(candidate_cap) is not int or not 16 <= candidate_cap <= 1048576:
        raise ValueError("candidate cap must be 16..1048576")
    profiles = {p.get("profile_id"): p for p in data.get("profiles", [])}
    grouped = defaultdict(list)
    steps = defaultdict(list)
    requests_by_step = defaultdict(list)
    seen_requests = set()
    seen_steps = set()
    jobs = Counter()
    job_times = defaultdict(list)
    seen_jobs = set()

    def collect(r):
        rid = r.get("request_id")
        if not rid or rid in seen_requests:
            raise ValueError("missing or duplicate request_id; refusing double-counted report")
        seen_requests.add(rid)
        grouped[(r.get("request_class") or "unrecorded", r.get("profile_id") or "unrecorded")].append(r)
        if r.get("step_id"):
            requests_by_step[r["step_id"]].append(r)

    for image in data.get("images", []):
        for job in image.get("jobs", []):
            jid = job.get("job_id")
            if not jid or jid in seen_jobs:
                raise ValueError("missing or duplicate job_id")
            seen_jobs.add(jid)
            plan = job.get("plan_version") or "unrecorded"
            jobs[plan] += 1
            elapsed = integer(job.get("elapsed_ms"))
            if elapsed is not None:
                job_times[plan].append(elapsed)
            for step in job.get("steps", []):
                sid = step.get("id")
                if not sid or sid in seen_steps:
                    raise ValueError("missing or duplicate step id")
                seen_steps.add(sid)
                steps[(step.get("name") or "unrecorded", step.get("profile_id") or "unrecorded")].append(step)
            for r in job.get("provider_requests", []):
                collect(r)
    for r in data.get("unbound_provider_requests", []):
        collect(r)

    step_rows = []
    for (name, profile), rows in sorted(steps.items()):
        elapsed, overhead, deferrals = [], [], []
        for s in rows:
            e = integer(s.get("step_elapsed_ms"))
            d = integer(s.get("capacity_deferrals"))
            if e is not None:
                elapsed.append(e)
            if d is not None:
                deferrals.append(d)
            calls = requests_by_step.get(s["id"], [])
            # Only compare a succeeded step with one known dispatched call
            # and one charged attempt. The remainder includes preparation,
            # queueing, settlement and commit, not just capacity wait.
            if (e is not None and s.get("state") == "succeeded" and s.get("attempts_used") == 1
                    and len(calls) == 1 and calls[0].get("state") == "succeeded"
                    and calls[0].get("attempt") == s.get("attempt")):
                call_ms = integer(calls[0].get("duration_ms"))
                if call_ms is not None and e >= call_ms:
                    overhead.append(e-call_ms)
        step_rows.append({"step": name, "profile_id": profile, "steps": len(rows),
                          "deferrals_recorded_steps": len(deferrals), "capacity_deferrals": sum(deferrals),
                          "step_elapsed_ms": distribution(elapsed), "non_provider_elapsed_ms": distribution(overhead)})
    return {"format": "booeluo.ai-efficiency-report.v1",
            "notes": ["Only records in this export; no provider calls or database changes.",
                      "Candidate cap is a historical counterfactual, not a quality guarantee or a new configured limit.",
                      "Paired reported cost excludes estimated and unknown billing; reservation is not spend.",
                      "Non-provider elapsed time includes preparation, scheduling and finalization; not exact queue time."],
            "jobs": [{"plan": p, "count": jobs[p], "elapsed_ms": distribution(job_times[p])} for p in sorted(jobs)],
            "request_groups": [{"request_class": k[0], "profile_id": k[1], **request_group(v, profiles, candidate_cap)}
                               for k,v in sorted(grouped.items())], "step_groups": step_rows,
            "request_count": len(seen_requests), "step_count": len(seen_steps)}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("diagnostics", type=Path)
    p.add_argument("--candidate-cap", type=int, default=8192)
    args = p.parse_args()
    try:
        with args.diagnostics.open(encoding="utf-8") as f:
            report = build_report(json.load(f, parse_float=Decimal), args.candidate_cap)
        print(json.dumps(report, indent=2, ensure_ascii=False))
    except (ValueError, OSError, TypeError, KeyError) as e:
        p.exit(2, "report failed: invalid or unreadable diagnostic export\n")


if __name__ == "__main__":
    main()
