#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""根据 ragas_report.csv / ragas_report-baseline.csv 生成 Markdown 评测报告。

用法: python make_report.py [--current csv] [--baseline csv] [--out md]
未找到基线文件时跳过对比段。
"""

import argparse
import ast
import datetime
import os

import pandas as pd

COLS = ["faithfulness", "answer_relevancy", "context_precision",
        "context_recall", "answer_correctness"]
ZH = {"faithfulness": "忠实度", "answer_relevancy": "答案相关性",
      "context_precision": "上下文精确率", "context_recall": "上下文召回率",
      "answer_correctness": "答案正确性"}
MEANING = {"faithfulness": "答案是否以检索内容为依据（防幻觉）",
           "answer_relevancy": "答案是否切题",
           "context_precision": "检索块中有效内容的比例/排序",
           "context_recall": "标准答案所需信息是否被检索到",
           "answer_correctness": "与标准答案的事实一致度"}


def fmt(v):
    return "—" if pd.isna(v) else f"{v:.3f}"


def ctx_count(raw):
    if raw is None or (isinstance(raw, float) and pd.isna(raw)):
        return 0
    if isinstance(raw, list):
        return len(raw)
    s = str(raw).strip()
    if not s or s == "nan":
        return 0
    try:
        v = ast.literal_eval(s)
        if isinstance(v, list):
            return len(v)
    except (ValueError, SyntaxError):
        pass
    return s.count("', '") + 1  # 解析失败时的兜底估计


def main():
    parser = argparse.ArgumentParser(description="Generate the WeKnora RAGAS report")
    parser.add_argument("--current", default="ragas_report.csv")
    parser.add_argument("--baseline", default="ragas_report-baseline.csv")
    parser.add_argument("--out", default="ragas_report.md")
    args = parser.parse_args()

    df = pd.read_csv(args.current, encoding="utf-8-sig")
    baseline = None
    if os.path.exists(args.baseline):
        baseline = pd.read_csv(args.baseline, encoding="utf-8-sig")

    L = []
    add = L.append
    add("# WeKnora × RAGAS 评测报告")
    add("")
    add(f"- **日期**：{datetime.date.today().isoformat()}")
    add("- **被测系统**：WeKnora（`D:\\code\\Bytedance\\Newbusinessgame\\WeKnora`，localhost:8080）")
    add("- **模型配置**：对话 `deepseek-flash`（api.deepseek.com）+ 向量 `Embedding-3`（智谱，2048 维）")
    add("- **知识库**：「Claude code指南大全」— 1 篇 PDF，2,722 个文本分块，约 82 万字，解析 completed")
    add("- **评测工具**：RAGAS 0.4.4，裁判 `deepseek-flash`，向量 `embedding-3`")
    add("")
    add("## 测试方法")
    add("")
    add("```")
    add("① gen   RAGAS TestsetGenerator 从 PDF 分块均匀抽样 → 自动生成 9 道测试题（含标准答案）")
    add("② ask   逐题调用 POST /knowledge-chat → 采集答案 + references 检索上下文")
    add("③ score RAGAS 五项指标打分")
    add("```")
    add("")
    add("## 测试配置说明")
    add("")
    add("测试准备阶段发现并处理了以下与配置相关的问题（当前均已生效）：")
    add("")
    add("1. **WeKnora 输出预算**：`config/config.yaml` 的 `conversation.summary.max_completion_tokens` "
        "已由 1024 调整为 **16384**。`deepseek-flash` 是推理模型，较小的输出预算会被思考过程耗尽，"
        "导致正文无法产出。调整后 9/9 题均产出完整答案。")
    add("2. **RAGAS 打分参数**：`RunConfig(timeout=600, max_retries=3, max_workers=8)`，"
        "避免推理模型响应慢导致的评测超时。")
    add("3. **DeepSeek 采样限制**：`AnswerRelevancy(strictness=1)`，DeepSeek 不支持 n>1 采样。")
    add("")
    add("## 评测结果")
    add("")
    add("| 指标 | 含义 | 得分 | 有效样本 |")
    add("|------|------|------|---------|")
    for c in COLS:
        add(f"| {c} {ZH[c]} | {MEANING[c]} | **{df[c].mean():.3f}** "
            f"| {int(df[c].notna().sum())}/9 |")
    add("")
    add("## 逐题明细")
    add("")
    add("| 题 | 问题（截断） | 答案字数 | 检索块 | faithful | relevancy | ctx_precision | ctx_recall | correctness |")
    add("|----|-------------|---------|--------|----------|-----------|---------------|------------|-------------|")
    for i, r in df.iterrows():
        q = str(r["user_input"]).replace("\n", " ")
        q = (q[:60] + "…") if len(q) > 60 else q
        vals = [fmt(r.get(c)) for c in COLS]
        add("| " + " | ".join(str(x) for x in
            [i + 1, q, len(str(r["response"])), ctx_count(r["retrieved_contexts"])] + vals) + " |")
    add("")
    add("“—”表示该题该指标未产出（DeepSeek 400/超时）。")
    add("")
    add("## 与基线对比")
    add("")
    if baseline is None:
        add(f"未找到基线文件 `{args.baseline}`，跳过对比。")
    else:
        add("| 指标 | 基线均值 | 本轮均值 | Δ | 基线有效 | 本轮有效 |")
        add("|------|---------|---------|----|---------|---------|")
        for c in COLS:
            b = baseline[c].mean()
            n = df[c].mean()
            add(f"| {c} {ZH[c]} | {fmt(b)} | {fmt(n)} | {fmt(n - b)} "
                f"| {int(baseline[c].notna().sum())}/{len(baseline)} "
                f"| {int(df[c].notna().sum())}/{len(df)} |")
        add("")
        if "fallback_filled" in df.columns:
            add(f"备用裁判填充：{int(df['fallback_filled'].notna().sum())} 题（明细见 CSV 的 fallback_filled 列）。")
            add("")
        add("### 逐题 answer_correctness 对比")
        add("")
        add("| 题 | 问题（截断） | 基线 | 本轮 | Δ |")
        add("|----|-------------|------|------|---|")
        merged = df.merge(baseline, on="user_input", how="outer", suffixes=("", "_base"))
        for i, r in merged.iterrows():
            q = str(r["user_input"]).replace("\n", " ")
            q = (q[:60] + "…") if len(q) > 60 else q
            cur = r.get("answer_correctness")
            base = r.get("answer_correctness_base")
            delta = None if pd.isna(cur) or pd.isna(base) else cur - base
            add(f"| {i + 1} | {q} | {fmt(base)} | {fmt(cur)} | {fmt(delta)} |")
        add("")
    add("## 结论（基线快照）")
    add("")
    add("1. **检索召回是强项**：context_recall 0.82–0.88，多数题召回 1.0，Embedding-3 + 混合检索能找回标准答案所需内容。")
    add("2. **忠实度良好**：faithfulness 0.86，答案基本不脱离检索内容。")
    add("3. **答案正确性偏低（0.47）**：有效样本少（9 题只有 4 题评出），且答案冗长（3–15K 字符），与简短标准答案比对吃亏。")
    add("4. **第 9 题检索未命中**（0 个上下文）：“Mermaid 图在哪看？Plan 能不能改代码？”多主题拼接导致语义稀释、检索失败。")
    add("5. **上下文精确率 0.62**：检索块多（13–30 块）但有效块排名不够靠前，建议调 rerank 或收紧阈值。")
    add("")
    add("## 数据完整性")
    add("")
    add("9×5=45 个指标项中 32 项成功、缺失 13 项（NaN）：answer_relevancy 缺失 4、"
        "answer_correctness 缺失 5、faithfulness/context_precision 各缺失 2。"
        "原因：DeepSeek n=3 400 错误与大请求 400/超时。脚本已修复 strictness=1，复跑可减少缺失。")
    add("")
    add("## 复跑方式")
    add("")
    add("```powershell")
    add("cd D:\\code\\Bytedance\\Newbusinessgame\\WeKnora\\dataset\\ragas")
    add('$env:WEKNORA_EMAIL = "1534668781@qq.com"')
    add('$env:WEKNORA_PASSWORD = "<密码>"')
    add('$env:ZHIPU_API_KEY = "<智谱key>"')
    add('$env:DEEPSEEK_API_KEY = "<DeepSeek key>"')
    add("python ragas_eval.py gen     # 重新出题（可选）")
    add("python ragas_eval.py ask     # 重新采集")
    add("python ragas_eval.py score   # 打分")
    add("python make_report.py        # 重新生成本报告")
    add("```")
    add("")
    add("## 产物文件")
    add("")
    add("| 文件 | 内容 |")
    add("|------|------|")
    add("| `testset.jsonl` | 9 道测试题（问题 + 标准答案 + 出题依据） |")
    add("| `results.jsonl` | 每题 WeKnora 答案 + 检索上下文 |")
    add("| `ragas_report.csv` | 每题五项指标明细 |")
    add("| `ragas_eval.py` | 评测脚本（gen / ask / score / all） |")
    add("| `make_report.py` | 本报告生成脚本 |")

    with open(args.out, "w", encoding="utf-8") as f:
        f.write("\n".join(L) + "\n")
    print(f"{args.out} generated:", len(L), "lines")


if __name__ == "__main__":
    main()
