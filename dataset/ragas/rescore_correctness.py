#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""单独重测 answer_correctness（并把事实 F1 与语义相似度拆开看）。

用法（在 dataset/ragas 目录）:
  python rescore_correctness.py                      # 默认 results-rerun.jsonl
  python rescore_correctness.py --results results.jsonl --tag base

依赖同 ragas_eval.py：DEEPSEEK_API_KEY（裁判）+ ZHIPU_API_KEY（向量）。
输出:
  answer_correctness-<tag>.csv  每题 factual_f1 / semantic_sim / answer_correctness
"""

import argparse
import asyncio
import json
import os
import sys

if sys.platform == "win32":
    asyncio.set_event_loop_policy(asyncio.WindowsSelectorEventLoopPolicy())

from ragas_eval import (EMB, JUDGE_DEEPSEEK, JUDGE_GLM, clean_answer_text,
                        judge_config)

METRIC = "answer_correctness"


def load_rows(path):
    with open(path, encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    for row in rows:
        row["response"] = clean_answer_text(row.get("response") or "")
    return rows


def run(df, cfg):
    from datasets import Dataset
    from langchain_openai import ChatOpenAI, OpenAIEmbeddings
    from ragas import evaluate
    from ragas.embeddings import LangchainEmbeddingsWrapper
    from ragas.llms import LangchainLLMWrapper
    from ragas.metrics import (AnswerCorrectness, AnswerSimilarity,
                               FactualCorrectness)
    from ragas.run_config import RunConfig

    llm = LangchainLLMWrapper(ChatOpenAI(
        model=cfg["model"], base_url=cfg["base_url"], api_key=cfg["api_key"],
        temperature=0, max_tokens=8192))
    emb = LangchainEmbeddingsWrapper(OpenAIEmbeddings(
        model=EMB["model"], base_url=EMB["base_url"], api_key=EMB["api_key"],
        check_embedding_ctx_length=False))
    sim = AnswerSimilarity(embeddings=emb)

    ds = Dataset.from_list([{
        "user_input": r["user_input"], "response": r["response"],
        "retrieved_contexts": r["retrieved_contexts"], "reference": r["reference"],
    } for r in df])

    # answer_correctness 默认 = 0.75*factual_f1 + 0.25*semantic_sim。
    # 四件一起评：既能看是哪一半拖低分数，也能用 precision 口径衡量
    # 「答案陈述是否被 reference 支持」——不惩罚 reference 之外的额外正确信息。
    metrics = [
        AnswerCorrectness(weights=[0.75, 0.25], answer_similarity=sim),
        FactualCorrectness(mode="f1"),
        FactualCorrectness(mode="precision"),
        sim,
    ]
    return evaluate(
        ds, metrics=metrics, llm=llm, embeddings=emb,
        raise_exceptions=False,
        run_config=RunConfig(timeout=600, max_retries=3, max_workers=8),
    ).to_pandas()


def main():
    parser = argparse.ArgumentParser(description="Re-score answer_correctness only")
    parser.add_argument("--results", default="results-rerun.jsonl")
    parser.add_argument("--tag", default="rerun")
    args = parser.parse_args()

    if not EMB["api_key"]:
        sys.exit("缺少 ZHIPU_API_KEY（语义相似度需要向量模型）")
    rows = load_rows(args.results)
    if not rows:
        sys.exit(f"{args.results} 为空")

    cfg = judge_config()
    print(f"裁判: {cfg['model']} ({cfg['base_url']})，题数 {len(rows)}")
    df = run(rows, cfg)

    print(df.mean(numeric_only=True))
    out = f"{METRIC}-{args.tag}.csv"
    df.to_csv(out, index=False, encoding="utf-8-sig")
    print(f"每题明细 -> {out}")

    # 与原 run 的 answer_correctness 对比，确认可复现性
    orig = f"ragas_report-{args.tag}.csv"
    if os.path.exists(orig):
        import pandas as pd
        old = pd.read_csv(orig, encoding="utf-8-sig")
        by_q = {str(r["user_input"]): r.get(METRIC) for _, r in old.iterrows()}
        diffs = []
        for _, r in df.iterrows():
            o = by_q.get(str(r["user_input"]))
            if o is not None and pd.notna(o) and pd.notna(r[METRIC]):
                diffs.append(abs(float(r[METRIC]) - float(o)))
        if diffs:
            print(f"与 {orig} 同题 |Δ| 均值 {sum(diffs)/len(diffs):.3f}，"
                  f"最大 {max(diffs):.3f}（N={len(diffs)}）")


if __name__ == "__main__":
    main()
