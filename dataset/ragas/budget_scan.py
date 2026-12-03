#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Offline budget calibration from an existing results-*.jsonl file.

Usage:
  python budget_scan.py --budget 24000 [--source results-p0.jsonl]

Writes results-budget{N}.jsonl, then score it with:
  python ragas_eval.py score --tag budget24000
"""

import argparse
import json


def truncate_contexts(contexts, max_chars):
    if max_chars <= 0:
        return contexts
    kept, used = [], 0
    for context in contexts:
        if kept and used + len(context) > max_chars:
            break
        kept.append(context)
        used += len(context)
    return kept


def main():
    parser = argparse.ArgumentParser(description="Offline context-budget scan")
    parser.add_argument("--budget", type=int, required=True)
    parser.add_argument("--source", default="results-p0.jsonl")
    args = parser.parse_args()

    with open(args.source, encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    out_path = f"results-budget{args.budget}.jsonl"
    with open(out_path, "w", encoding="utf-8") as f:
        for row in rows:
            row["retrieved_contexts"] = truncate_contexts(
                row.get("retrieved_contexts") or [], args.budget)
            f.write(json.dumps(row, ensure_ascii=False) + "\n")
    print(f"{len(rows)} rows -> {out_path}")


if __name__ == "__main__":
    main()
