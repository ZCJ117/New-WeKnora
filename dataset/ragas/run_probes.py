#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Run the 5 regression probes against a live WeKnora instance.

Usage: python run_probes.py [--tag baseline] [--agent-id ID] [--probes file.jsonl]
Exit code 1 when any probe fails.
"""

import argparse
import json
import re
import sys

from ragas_eval import ask_one, clean_answer_text, find_kb, login, BASE


def evaluate_assertions(raw_answer, contexts, assertions):
    cleaned = clean_answer_text(raw_answer)
    failures = []
    manual = False
    for assertion in assertions:
        kind = assertion.get("type")
        value = assertion.get("value")
        if kind == "min_contexts":
            if len(contexts) < int(value):
                failures.append(f"contexts {len(contexts)} < {value}")
        elif kind == "min_valid_refs":
            valid = sum(1 for c in contexts if str(c).strip())
            if valid < int(value):
                failures.append(f"valid refs {valid} < {value}")
        elif kind == "min_kb_tags":
            count = len(re.findall(r"<kb\b", raw_answer, re.IGNORECASE))
            if count < int(value):
                failures.append(f"kb tags {count} < {value}")
        elif kind == "keywords_any":
            if not any(str(k).lower() in cleaned.lower() for k in value):
                failures.append(f"none of keywords {value} present")
        elif kind == "keywords_all":
            missing = [k for k in value if str(k).lower() not in cleaned.lower()]
            if missing:
                failures.append(f"missing keywords {missing}")
        elif kind == "forbid_tags":
            for tag in value:
                if re.search(rf"<{re.escape(tag)}\b", raw_answer, re.IGNORECASE):
                    failures.append(f"forbidden tag <{tag}> present")
        elif kind == "max_answer_chars":
            if len(cleaned) > int(value):
                failures.append(f"answer {len(cleaned)} chars > {value}")
        elif kind == "manual":
            manual = True
    return failures, manual


def main():
    parser = argparse.ArgumentParser(description="WeKnora regression probes")
    parser.add_argument("--tag", default="", help="output suffix, e.g. baseline/deep/smart")
    parser.add_argument("--agent-id", default="", help="run probes through agent-chat with this agent")
    parser.add_argument("--probes", default="regression_probes.jsonl", help="probe JSONL path")
    args = parser.parse_args()

    with open(args.probes, encoding="utf-8") as f:
        probes = [json.loads(line) for line in f if line.strip()]

    s = login()
    kb = find_kb(s)
    r = s.post(f"{BASE}/sessions", json={"title": "ragas-probes", "description": ""}, timeout=30)
    r.raise_for_status()
    session_id = r.json()["data"]["id"]

    out_path = f"probe_results-{args.tag}.jsonl" if args.tag else "probe_results.jsonl"
    failed = 0
    rows = []
    for probe in probes:
        question = probe["user_input"]
        raw_answer, contexts, _ = ask_one(
            s, session_id, kb["id"], question, clean=False, agent_id=args.agent_id or None)
        if probe.get("follow_up"):
            raw_answer, contexts, _ = ask_one(
                s, session_id, kb["id"], probe["follow_up"], clean=False,
                agent_id=args.agent_id or None)
        failures, manual = evaluate_assertions(raw_answer, contexts, probe["assertions"])
        status = "FAIL" if failures else ("MANUAL" if manual else "PASS")
        if failures:
            failed += 1
        rows.append({"id": probe["id"], "status": status,
                     "failures": failures, "question": question,
                     "answer": clean_answer_text(raw_answer),
                     "context_count": len(contexts)})
        print(f"{probe['id']}: {status} contexts={len(contexts)} "
              f"answer_chars={len(clean_answer_text(raw_answer))} {failures}")

    with open(out_path, "w", encoding="utf-8") as f:
        for row in rows:
            f.write(json.dumps(row, ensure_ascii=False) + "\n")
    print(f"probe results -> {out_path}")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
