#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Offline top-k / elbow ablation over an existing RAGAS results file.

Usage:
  python precision_ablation.py --source results-p1-llm.jsonl \
      --ks 4,6,8,10,12,16,30 --floors 0.25,0.35,0.5 --out ablation-p1-llm.csv
  python precision_ablation.py --source results.jsonl --dry-run
"""

import argparse
import json


def elbow_k(scores, floor, min_keep=4, limit=None):
    """Same clamp as Go elbowK: count(score >= top*floor), [min_keep, limit]."""
    n = len(scores)
    if n == 0:
        return 0
    if limit is None or limit <= 0 or limit > n:
        limit = n
    if min_keep < 0:
        min_keep = 0
    elif min_keep == 0:
        min_keep = 4
    if min_keep > limit:
        min_keep = limit
    if floor == 0:
        floor = 0.35
    top = max(scores) if scores else 0.0
    if top <= 0 or floor is None or floor < 0:
        return limit
    count = sum(1 for score in scores if score >= top * floor)
    return max(min_keep, min(count, limit))


def simulate_contexts(contexts, scores=None, k=10, floor=None, min_keep=4):
    """Reorder by score and apply top-k or elbow; prefix when scores are absent."""
    if not contexts:
        return []
    if k is None or k <= 0 or k > len(contexts):
        k = len(contexts)
    if scores is None or len(scores) != len(contexts):
        return contexts[:k]
    order = sorted(range(len(contexts)), key=lambda i: (-scores[i], i))
    if floor is None or floor < 0:
        return [contexts[i] for i in order[:k]]
    cut = elbow_k([scores[i] for i in order], floor, min_keep, k)
    return [contexts[i] for i in order[:cut]]


def load_rows(path):
    with open(path, encoding="utf-8") as f:
        return [json.loads(line) for line in f if line.strip()]


def build_rows(rows, k, floor):
    out = []
    for row in rows:
        contexts = row.get("retrieved_contexts") or []
        scores = row.get("retrieved_context_scores") or []
        out.append({
            "user_input": row["user_input"],
            "response": row.get("response", ""),
            "retrieved_contexts": simulate_contexts(contexts, scores, k, floor),
            "reference": row.get("reference", ""),
        })
    return out


def score_rows(rows):
    from datasets import Dataset
    from langchain_openai import ChatOpenAI
    from ragas import evaluate
    from ragas.llms import LangchainLLMWrapper
    from ragas.metrics import ContextPrecision
    from ragas.run_config import RunConfig

    from ragas_eval import judge_config

    cfg = judge_config()
    llm = LangchainLLMWrapper(ChatOpenAI(
        model=cfg["model"], base_url=cfg["base_url"], api_key=cfg["api_key"],
        temperature=0, max_tokens=8192))
    ds = Dataset.from_list(rows)
    df = evaluate(
        ds, metrics=[ContextPrecision()], llm=llm,
        raise_exceptions=False,
        run_config=RunConfig(timeout=600, max_retries=3, max_workers=8),
    ).to_pandas()
    return float(df["context_precision"].mean()), len(df)


def main():
    parser = argparse.ArgumentParser(description="Offline context-precision ablation")
    parser.add_argument("--source", default="results-p1-llm.jsonl")
    parser.add_argument("--ks", default="10")
    parser.add_argument("--floors", default="", help="comma-separated elbow coefficients")
    parser.add_argument("--min-keep", type=int, default=4)
    parser.add_argument("--out", default="")
    parser.add_argument("--dry-run", action="store_true", help="print context counts, no RAGAS call")
    args = parser.parse_args()

    rows = load_rows(args.source)
    without_scores = sum(1 for r in rows if not r.get("retrieved_context_scores"))
    if without_scores:
        print(f"warning: {without_scores}/{len(rows)} rows have no scores; those runs use top-k only")

    ks = [int(x) for x in args.ks.split(",") if x.strip()]
    floors = [float(x) for x in args.floors.split(",") if x.strip()] or [None]
    results = []
    for k in ks:
        for floor in floors:
            simulated = build_rows(rows, k, floor)
            avg_ctx = sum(len(r["retrieved_contexts"]) for r in simulated) / max(len(simulated), 1)
            label = f"k={k}" + (f",floor={floor}" if floor is not None else ",topk")
            if args.dry_run:
                print(f"{label}: avg_contexts={avg_ctx:.2f}")
                continue
            precision, n = score_rows(simulated)
            results.append((label, precision, n, avg_ctx))
            print(f"{label}: context_precision={precision:.4f} n={n} avg_contexts={avg_ctx:.2f}")

    if args.out and results:
        import pandas as pd
        pd.DataFrame(results, columns=["config", "context_precision", "n", "avg_contexts"]).to_csv(
            args.out, index=False, encoding="utf-8-sig")
        print(f"-> {args.out}")


if __name__ == "__main__":
    main()
