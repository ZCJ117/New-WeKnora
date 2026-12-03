# WeKnora RAG 答案正确性优化 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 WeKnora 中落地已批准的 RAG 答案正确性优化：先加固评测 harness，再按 P0（提示词/子查询/限额/上下文预算）→ P1（切分与入库）顺序改造，最终以 RAGAS 9 题 + 5 探针验收。

**Architecture:** 所有改动都挂在现有事件式 RAG 管线（`ChatManage` + `chat_pipeline` 插件）与 Go chunker 上：提示词与 fallback 是配置内容替换；子查询解析复用一次改写调用并在 `PluginSearch` 内做 RRF 融合；`FILTER_TOP_K` 增加按文档限额；新增 `CONTEXT_BUDGET` 插件；入库路径在切分前做保 rune 偏移的页眉页脚清洗并把空 strategy 默认到 `auto`。评测侧加固答案清洗、NaN 兜底、归档命名与回归探针。

**Tech Stack:** Go 1.26（`GOTOOLCHAIN=go1.26.0`）、PostgreSQL halfvec + BM25、Python 3 + RAGAS 0.4.4 + requests、YAML 提示词模板。

**Spec:** `docs/superpowers/specs/2026-12-03-weknora-rag-answer-correctness-design.md`

## Global Constraints

- 所有 Go 命令在 `D:/code/Bytedance/Newbusinessgame/WeKnora` 仓库根执行，并用 `GOTOOLCHAIN=go1.26.0` 前缀（本机 go.mod 版本高于默认工具链）。
- 本地无 cgo，禁止本地跑 `-race`；`-race` 留给 CI。
- 不改 HTTP API 形状、SSE 事件形状、`<ref>` → `<kb/>` 引用协议；`CONTEXT_BUDGET` 是内部 stage，不新增 SSE 事件。
- rerank 必须保持可选：无模型时整条管线行为不退化，全部门槛在无 rerank 下验收。
- 兼容性允许直接改默认值并要求演示 KB 重建索引；API/SSE/引用协议除外。
- 每个任务遵循 TDD：先写失败测试 → 运行确认失败 → 最小实现 → 运行通过 → 提交。一次提交只包含本任务文件。
- 提交信息用现有仓库风格（Conventional Commits，英文 subject）。
- 不把真实密码/API key 写进任何文件或提交；RAGAS 命令使用本机已导出的环境变量。
- 评测轮次必须归档：`results-baseline.jsonl`、`results-p0.jsonl`、`results-p1.jsonl` 及对应 CSV/Markdown。

---

## File Structure

**新增**

- `internal/infrastructure/chunker/clean_artifacts.go` — 保 rune 偏移的页眉/页脚/页码清洗纯函数。
- `internal/infrastructure/chunker/clean_artifacts_test.go`
- `internal/application/service/chat_pipeline/context_budget.go` — 上下文预算选择器 + `PluginContextBudget`。
- `internal/application/service/chat_pipeline/context_budget_test.go`
- `internal/config/prompt_templates_test.go` — 校验 `default_kb` / fallback 内容与温度配置。
- `internal/config/rewrite_prompt_test.go` — 校验 `sub_queries` 契约。
- `internal/config/context_budget_config_test.go` — 校验 `EffectiveContextMaxChars`。
- `internal/types/chat_manage_pipeline_test.go` — 校验 `Pipeline` 中 `CONTEXT_BUDGET` 位置。
- `internal/application/service/chat_pipeline/query_understand_subqueries_test.go`
- `internal/application/service/chat_pipeline/search_subqueries_test.go`
- `internal/application/service/chunking_config_test.go` — 校验 strategy 默认注入。
- `internal/reranking/fallback_keep_test.go`
- `dataset/ragas/test_answer_cleaning.py`
- `dataset/ragas/test_score_merge.py`
- `dataset/ragas/test_probes.py`
- `dataset/ragas/test_budget_scan.py`
- `dataset/ragas/regression_probes.jsonl`
- `dataset/ragas/run_probes.py`
- `dataset/ragas/budget_scan.py`
- `dataset/ragas/reparse_kb.py`
- `docs/rerank-integration.md`

**修改**

- `config/config.yaml`、`config/prompt_templates/{system_prompt,fallback,rewrite}.yaml`
- `internal/config/config.go`
- `internal/types/chat_manage.go`、`internal/types/rerank.go`
- `internal/application/service/session_knowledge_qa.go`
- `internal/application/service/chat_pipeline/{query_understand,search,filter_top_k,rerank}.go`
- `internal/application/service/{knowledge_process,knowledge_create}.go`
- `internal/container/container.go`
- `internal/reranking/rerank.go`
- `dataset/ragas/ragas_eval.py`、`dataset/ragas/make_report.py`

---

## Task 1: RAGAS harness — 答案清洗、轮次归档、`--limit` 冒烟

**Files:**
- Modify: `dataset/ragas/ragas_eval.py`
- Test: `dataset/ragas/test_answer_cleaning.py` (create)

**Interfaces:**
- Produces: `clean_answer_text(text: str) -> str`；模块级 `TAG: str`、`LIMIT: int`；`artifact_path(base: str, ext: str) -> str`；`limit_items(items: list, limit: int) -> list`；`ask_one(..., clean: bool = True)`。

- [ ] **Step 1: 写失败测试**

创建 `dataset/ragas/test_answer_cleaning.py`：

```python
import unittest

import ragas_eval


class CleanAnswerTextTest(unittest.TestCase):
    def test_removes_think_block(self):
        self.assertEqual(
            ragas_eval.clean_answer_text("<think>secret draft</think>visible"),
            "visible",
        )

    def test_removes_kb_web_ref_tags(self):
        raw = '答案<kb doc="d" chunk_id="c" kb_id="k"/>完<web url="u"/>尾<ref id="chunk://1"/>'
        self.assertEqual(ragas_eval.clean_answer_text(raw), "答案完尾")

    def test_collapses_extra_blank_lines(self):
        self.assertEqual(ragas_eval.clean_answer_text("a\n\n\n\nb"), "a\n\nb")

    def test_keeps_plain_chinese_text(self):
        text = "Plan 模式禁止修改代码。"
        self.assertEqual(ragas_eval.clean_answer_text(text), text)

    def test_none_becomes_empty(self):
        self.assertEqual(ragas_eval.clean_answer_text(None), "")


class ArtifactPathTest(unittest.TestCase):
    def tearDown(self):
        ragas_eval.TAG = ""

    def test_untagged_paths(self):
        ragas_eval.TAG = ""
        self.assertEqual(ragas_eval.artifact_path("results", "jsonl"), "results.jsonl")

    def test_tagged_paths(self):
        ragas_eval.TAG = "p0"
        self.assertEqual(ragas_eval.artifact_path("results", "jsonl"), "results-p0.jsonl")
        self.assertEqual(ragas_eval.artifact_path("ragas_report", "csv"), "ragas_report-p0.csv")


class LimitItemsTest(unittest.TestCase):
    def test_zero_keeps_all(self):
        self.assertEqual(ragas_eval.limit_items([1, 2, 3], 0), [1, 2, 3])

    def test_positive_slices(self):
        self.assertEqual(ragas_eval.limit_items([1, 2, 3], 2), [1, 2])


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd dataset/ragas
python -m unittest -v test_answer_cleaning
```

Expected: FAIL/ERROR — `AttributeError: module 'ragas_eval' has no attribute 'clean_answer_text'`。

- [ ] **Step 3: 实现清洗与归档命名**

在 `dataset/ragas/ragas_eval.py` 顶部导入区加入 `import re`，并在配置区之后加入：

```python
# 模型输出的私有/公开引用标记与思考过程不进入 RAGAS 正文。
_THINK_RE = re.compile(r"<think\b[^>]*>.*?</think\s*>", re.IGNORECASE | re.DOTALL)
_CITATION_TAG_RE = re.compile(r"</?(?:kb|web|ref)\b[^>]*>", re.IGNORECASE)
_INLINE_WS_RE = re.compile(r"[ \t]{2,}")
_BLANK_LINES_RE = re.compile(r"\n{3,}")


def clean_answer_text(text):
    """Strip think blocks and citation tags before scoring or display."""
    text = _THINK_RE.sub("", text or "")
    text = _CITATION_TAG_RE.sub("", text)
    text = _INLINE_WS_RE.sub(" ", text)
    text = _BLANK_LINES_RE.sub("\n\n", text)
    return text.strip()


TAG = ""
LIMIT = 0


def artifact_path(base, ext):
    suffix = f"-{TAG}" if TAG else ""
    return f"{base}{suffix}.{ext}"


def results_path():
    return artifact_path("results", "jsonl")


def report_path():
    return artifact_path("ragas_report", "csv")


def limit_items(items, limit):
    return items[:limit] if limit > 0 else items
```

修改 `ask_one` 签名与返回：

```python
def ask_one(s, session_id, kb_id, question, clean=True):
    ...
    answer = "".join(answer_parts)
    return (clean_answer_text(answer) if clean else answer), contexts
```

修改 `cmd_ask`：

```python
    items = limit_items(items, LIMIT)
    ...
        with open(results_path(), "w", encoding="utf-8") as f:
            for x in results:
                f.write(json.dumps(x, ensure_ascii=False) + "\n")
    print(f"已保存 {results_path()}")
```

修改 `cmd_score` 读取与清洗、输出路径：

```python
    with open(results_path(), encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    for row in rows:
        row["response"] = clean_answer_text(row.get("response") or "")
    ...
    df.to_csv(report_path(), index=False, encoding="utf-8-sig")
    print(f"每题明细 -> {report_path()}")
```

替换文件底部入口：

```python
if __name__ == "__main__":
    import argparse

    parser = argparse.ArgumentParser(description="WeKnora RAGAS evaluation")
    parser.add_argument("cmd", choices=["gen", "ask", "score", "all"])
    parser.add_argument("--limit", type=int, default=0, help="only run the first N questions")
    parser.add_argument("--tag", default="", help="artifact suffix, e.g. baseline/p0/p1")
    args = parser.parse_args()
    TAG = args.tag.strip()
    LIMIT = max(0, args.limit)
    {"gen": cmd_gen, "ask": cmd_ask, "score": cmd_score, "all": cmd_all}[args.cmd]()
```

- [ ] **Step 4: 运行测试与语法检查**

```bash
cd dataset/ragas
python -m unittest -v test_answer_cleaning
python -m py_compile ragas_eval.py
```

Expected: 9 tests PASS，`py_compile` 无输出。

- [ ] **Step 5: 提交**

```bash
git add dataset/ragas/ragas_eval.py dataset/ragas/test_answer_cleaning.py
git commit -m "feat(eval): clean citation tags and tag RAGAS artifacts"
```

---

## Task 2: NaN 兜底裁判 + before/after 报告 + 采集基线

**Files:**
- Modify: `dataset/ragas/ragas_eval.py`
- Modify: `dataset/ragas/make_report.py`
- Test: `dataset/ragas/test_score_merge.py` (create)

**Interfaces:**
- Consumes: Task 1 的 `TAG` / `report_path()` / `results_path()`。
- Produces: `merge_missing(primary_rows, fallback_rows, metrics=METRIC_COLS) -> (rows, filled:int)`；`other_judge_config() -> dict | None`；`make_report.py --baseline <csv> --out <md>`。

- [ ] **Step 1: 写失败测试**

创建 `dataset/ragas/test_score_merge.py`：

```python
import unittest

from ragas_eval import merge_missing

NAN = float("nan")


class MergeMissingTest(unittest.TestCase):
    def test_fills_only_missing_cells(self):
        primary = [{"user_input": "q", "faithfulness": NAN, "answer_relevancy": 0.5}]
        fallback = [{"user_input": "q", "faithfulness": 0.9, "answer_relevancy": 0.1}]
        merged, filled = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["faithfulness"], 0.9)
        self.assertEqual(merged[0]["answer_relevancy"], 0.5)
        self.assertEqual(filled, 1)

    def test_leaves_unmatched_rows_untouched(self):
        primary = [{"user_input": "q1", "faithfulness": NAN}]
        fallback = [{"user_input": "q2", "faithfulness": 0.9}]
        merged, filled = merge_missing(primary, fallback)
        self.assertTrue(merged[0]["faithfulness"] != merged[0]["faithfulness"])  # still NaN
        self.assertEqual(filled, 0)

    def test_treats_none_and_nan_string_as_missing(self):
        primary = [{"user_input": "q", "context_precision": None, "context_recall": "nan"}]
        fallback = [{"user_input": "q", "context_precision": 0.7, "context_recall": 0.8}]
        merged, filled = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["context_precision"], 0.7)
        self.assertEqual(merged[0]["context_recall"], 0.8)
        self.assertEqual(filled, 2)

    def test_records_which_metrics_came_from_the_backup(self):
        primary = [{"user_input": "q", "faithfulness": NAN}]
        fallback = [{"user_input": "q", "faithfulness": 0.9}]
        merged, _ = merge_missing(primary, fallback)
        self.assertEqual(merged[0]["fallback_filled"], "faithfulness")


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: 运行测试确认失败**

```bash
cd dataset/ragas
python -m unittest -v test_score_merge
```

Expected: FAIL — `ImportError: cannot import name 'merge_missing'`。

- [ ] **Step 3: 实现 NaN 兜底与报告对比**

在 `ragas_eval.py` 的常量区加入：

```python
METRIC_COLS = [
    "faithfulness", "answer_relevancy", "context_precision",
    "context_recall", "answer_correctness",
]


def _is_missing(value):
    if value is None:
        return True
    if isinstance(value, float) and value != value:
        return True
    return isinstance(value, str) and value.strip().lower() in {"", "nan"}


def merge_missing(primary_rows, fallback_rows, metrics=METRIC_COLS):
    """Fill only NaN metric cells of primary rows from fallback rows (by question)."""
    by_question = {str(r.get("user_input", "")): r for r in fallback_rows}
    filled = 0
    for row in primary_rows:
        other = by_question.get(str(row.get("user_input", "")))
        if other is None:
            continue
        filled_here = []
        for metric in metrics:
            if _is_missing(row.get(metric)) and not _is_missing(other.get(metric)):
                row[metric] = other[metric]
                filled_here.append(metric)
                filled += 1
        if filled_here:
            row["fallback_filled"] = ",".join(filled_here)
    return primary_rows, filled


def other_judge_config():
    """Return the backup judge, or None when the other key is not configured."""
    primary = judge_config()
    if primary["base_url"] == JUDGE_GLM["base_url"]:
        return JUDGE_DEEPSEEK if JUDGE_DEEPSEEK["api_key"] else None
    return JUDGE_GLM if JUDGE_GLM["api_key"] else None
```

把 `cmd_score` 中 `evaluate(...)` 调用替换为可复用的内嵌函数，并在主评测后做 NaN 补充：

```python
def cmd_score():
    """③ RAGAS 五项指标打分（主裁判 + NaN 兜底 + 归档）"""
    import pandas as pd
    from datasets import Dataset
    from langchain_openai import ChatOpenAI, OpenAIEmbeddings
    from ragas import evaluate
    from ragas.embeddings import LangchainEmbeddingsWrapper
    from ragas.llms import LangchainLLMWrapper
    from ragas.metrics import (AnswerCorrectness, AnswerRelevancy, ContextPrecision,
                               ContextRecall, Faithfulness)
    from ragas.run_config import RunConfig

    with open(results_path(), encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    if not rows:
        sys.exit(f"{results_path()} 为空，请先运行 ask")
    for row in rows:
        row["response"] = clean_answer_text(row.get("response") or "")

    ds = Dataset.from_list([{
        "user_input": r["user_input"], "response": r["response"],
        "retrieved_contexts": r["retrieved_contexts"], "reference": r["reference"],
    } for r in rows])

    metrics = lambda: [Faithfulness(), AnswerRelevancy(strictness=1), ContextPrecision(),
                       ContextRecall(), AnswerCorrectness()]

    def run(dataset, cfg):
        llm = LangchainLLMWrapper(ChatOpenAI(
            model=cfg["model"], base_url=cfg["base_url"], api_key=cfg["api_key"],
            temperature=0, max_tokens=8192))
        emb = LangchainEmbeddingsWrapper(OpenAIEmbeddings(
            model=EMB["model"], base_url=EMB["base_url"], api_key=EMB["api_key"],
            check_embedding_ctx_length=False))
        return evaluate(
            dataset, metrics=metrics(), llm=llm, embeddings=emb,
            raise_exceptions=False,
            run_config=RunConfig(timeout=600, max_retries=3, max_workers=8),
        ).to_pandas()

    primary_cfg = judge_config()
    print(f"主裁判: {primary_cfg['model']} ({primary_cfg['base_url']})")
    df = run(ds, primary_cfg)

    backup_cfg = other_judge_config()
    missing = df[df[METRIC_COLS].isna().any(axis=1)]
    if len(missing) > 0 and backup_cfg is not None:
        print(f"NaN 兜底：{len(missing)} 题改用备用裁判 {backup_cfg['model']}")
        subset = Dataset.from_pandas(
            missing[["user_input", "response", "retrieved_contexts", "reference"]]
            .reset_index(drop=True)
        )
        fb_df = run(subset, backup_cfg)
        merged, filled = merge_missing(df.to_dict("records"), fb_df.to_dict("records"))
        df = pd.DataFrame(merged)
        fallback_csv = report_path().replace(".csv", "-fallback.csv")
        fb_df.to_csv(fallback_csv, index=False, encoding="utf-8-sig")
        print(f"备用裁判填充 {filled} 个指标单元格，明细 -> {fallback_csv}")
    elif len(missing) > 0:
        print(f"仍有 {len(missing)} 题缺失指标，且没有备用裁判 key；按 NaN 单列")

    print(df.mean(numeric_only=True))
    df.to_csv(report_path(), index=False, encoding="utf-8-sig")
    print(f"每题明细 -> {report_path()}")
```

修改 `make_report.py`：

```python
import argparse
import ast
import datetime
import os

import pandas as pd
```

把 `main()` 开头改为参数解析与动态日期：

```python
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
```

在逐题明细表之后、`## 结论` 之前插入对比段：

```python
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
```

并把 `## 结论` 改为 `## 结论（基线快照）`，结尾写文件处改为：

```python
    with open(args.out, "w", encoding="utf-8") as f:
        f.write("\n".join(L) + "\n")
    print(f"{args.out} generated:", len(L), "lines")
```

- [ ] **Step 4: 运行测试**

```bash
cd dataset/ragas
python -m unittest -v test_score_merge
python -m py_compile ragas_eval.py make_report.py
```

Expected: 4 tests PASS，`py_compile` 无输出。

- [ ] **Step 5: 采集加固后的基线（人工步骤，代码未改，必须现在做）**

确认后端运行在 `localhost:8080`、本机已导出 `WEKNORA_EMAIL` / `WEKNORA_PASSWORD` / `ZHIPU_API_KEY` / `DEEPSEEK_API_KEY`，然后：

```bash
cd dataset/ragas
python ragas_eval.py ask --tag baseline
python ragas_eval.py score --tag baseline
```

Expected: 生成 `results-baseline.jsonl`、`ragas_report-baseline.csv`；覆盖率目标 ≥40/45。若 `<40/45`，先重跑一次 `score --tag baseline`（RAGAS 单题失败有随机性），仍不足则在报告中单列，不得把 NaN 当 0。

- [ ] **Step 6: 提交**

```bash
git add dataset/ragas/ragas_eval.py dataset/ragas/make_report.py dataset/ragas/test_score_merge.py dataset/ragas/results-baseline.jsonl dataset/ragas/ragas_report-baseline.csv
git commit -m "feat(eval): add fallback judge, tagged artifacts, before/after report"
```

---

## Task 3: 回归探针（5 题）与探针运行器

**Files:**
- Create: `dataset/ragas/regression_probes.jsonl`
- Create: `dataset/ragas/run_probes.py`
- Test: `dataset/ragas/test_probes.py` (create)

**Interfaces:**
- Consumes: `ragas_eval.login/find_kb/ask_one/clean_answer_text`（`ask_one(..., clean=False)` 取原始答案）。
- Produces: `evaluate_assertions(raw_answer, contexts, assertions) -> (failures:list[str], manual:bool)`；`python run_probes.py --tag baseline`。

- [ ] **Step 1: 写失败测试**

创建 `dataset/ragas/test_probes.py`：

```python
import unittest

from run_probes import evaluate_assertions


class EvaluateAssertionsTest(unittest.TestCase):
    def test_min_contexts_fails_below_value(self):
        failures, manual = evaluate_assertions(
            "答案", ["c1"], [{"type": "min_contexts", "value": 2}])
        self.assertEqual(len(failures), 1)
        self.assertFalse(manual)

    def test_min_valid_refs_counts_non_empty_contexts(self):
        failures, _ = evaluate_assertions(
            "答案", ["c1", "", "  "],
            [{"type": "min_valid_refs", "value": 2}])
        self.assertEqual(len(failures), 1)

    def test_keywords_any_passes_when_one_matches(self):
        failures, _ = evaluate_assertions(
            "Mermaid 在线版可以看", ["c1"],
            [{"type": "keywords_any", "value": ["Mermaid", "github"]}])
        self.assertEqual(failures, [])

    def test_keywords_all_requires_every_keyword(self):
        failures, _ = evaluate_assertions(
            "ANTHROPIC_API_KEY 已配置", ["c1"],
            [{"type": "keywords_all", "value": ["ANTHROPIC_API_KEY", "claude-sonnet-4-20250514"]}])
        self.assertEqual(len(failures), 1)

    def test_forbid_tags_checks_raw_answer(self):
        failures, _ = evaluate_assertions(
            "x<ref id='chunk://1'/>y", ["c1"],
            [{"type": "forbid_tags", "value": ["ref", "think"]}])
        self.assertEqual(len(failures), 1)

    def test_min_kb_tags_counts_public_citations(self):
        failures, _ = evaluate_assertions(
            'a<kb doc="d" chunk_id="c" kb_id="k"/>b', ["c1"],
            [{"type": "min_kb_tags", "value": 1}])
        self.assertEqual(failures, [])

    def test_max_answer_chars_uses_cleaned_length(self):
        failures, _ = evaluate_assertions(
            "<kb doc='d' chunk_id='c' kb_id='k'/>12345", ["c1"],
            [{"type": "max_answer_chars", "value": 5}])
        self.assertEqual(failures, [])

    def test_manual_flag_reported(self):
        _, manual = evaluate_assertions("答案", ["c1"], [{"type": "manual"}])
        self.assertTrue(manual)


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: 运行确认失败**

```bash
cd dataset/ragas
python -m unittest -v test_probes
```

Expected: FAIL — `ModuleNotFoundError: No module named 'run_probes'`。

- [ ] **Step 3: 写探针文件与运行器**

创建 `dataset/ragas/regression_probes.jsonl`（UTF-8，每行一个 JSON）：

```json
{"id":"P1-multi-topic","user_input":"Mermaid 图哪里看？六模式里 Plan 能改代码吗？","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["Mermaid","mermaid"]},{"type":"max_answer_chars","value":8000},{"type":"manual"}]}
{"id":"P2-unanswerable","user_input":"这份文档里有没有提到 Claude Code 的作者获得图灵奖的年份？","assertions":[{"type":"max_answer_chars","value":1500},{"type":"forbid_tags","value":["ref","think"]},{"type":"manual"}]}
{"id":"P3-exact-value","user_input":"这个 Claude Code 完全指南里，小红书 ID 是哪个？","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["bcefghj"]},{"type":"max_answer_chars","value":3000}]}
{"id":"P4-citation","user_input":"Claude Code 的权限模式有哪几种？请简要列出。","assertions":[{"type":"min_contexts","value":1},{"type":"min_valid_refs","value":1},{"type":"min_kb_tags","value":1},{"type":"forbid_tags","value":["ref","think"]},{"type":"max_answer_chars","value":6000}]}
{"id":"P5-follow-up","user_input":"Claude Code 的权限模式有哪几种？","follow_up":"那 Plan 模式能改代码吗？","assertions":[{"type":"min_contexts","value":1},{"type":"keywords_any","value":["Plan","plan"]},{"type":"max_answer_chars","value":4000},{"type":"manual"}]}
```

创建 `dataset/ragas/run_probes.py`：

```python
#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Run the 5 regression probes against a live WeKnora instance.

Usage: python run_probes.py [--tag baseline]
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
    parser.add_argument("--tag", default="", help="output suffix, e.g. baseline/p0/p1")
    args = parser.parse_args()

    with open("regression_probes.jsonl", encoding="utf-8") as f:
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
        raw_answer, contexts = ask_one(s, session_id, kb["id"], question, clean=False)
        if probe.get("follow_up"):
            raw_answer, contexts = ask_one(
                s, session_id, kb["id"], probe["follow_up"], clean=False)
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
```

- [ ] **Step 4: 运行单测与既有引用不变量回归**

```bash
cd dataset/ragas
python -m unittest -v test_probes
cd ../..
GOTOOLCHAIN=go1.26.0 go test ./internal/modelcontext
```

Expected: 8 tests PASS；`internal/modelcontext` 全绿。该包既有测试已覆盖「未知 ref 消失」（`sources_test.go` 的 `TestStreamExpanderHoldsSplitReferenceAndDropsUnknown`）与「模型自写 `<kb>` 剥离」（`sources_test.go` 中 `x <kb doc="forged" .../> y` 用例），本计划不重复写同一断言，验收时以整包回归为准。

- [ ] **Step 5: 记录基线探针结果（预期有失败）**

```bash
cd dataset/ragas
python run_probes.py --tag baseline || true
```

Expected: 输出各探针状态并写 `probe_results-baseline.jsonl`。这是基线快照，失败不阻塞后续任务；P1/P2/P5 的 `MANUAL` 需要人工读答案确认。

- [ ] **Step 6: 提交**

```bash
git add dataset/ragas/regression_probes.jsonl dataset/ragas/run_probes.py dataset/ragas/test_probes.py dataset/ragas/probe_results-baseline.jsonl
git commit -m "test(eval): add five RAG regression probes"
```

---

## Task 4: 提示词、fallback 与生成温度（P0a）

**Files:**
- Modify: `config/prompt_templates/system_prompt.yaml`
- Modify: `config/prompt_templates/fallback.yaml`
- Modify: `config/config.yaml`
- Test: `internal/config/prompt_templates_test.go` (create)

**Interfaces:**
- Produces: 新的 `default_kb`、`default_fallback_prompt` 文本；`conversation.summary.temperature: 0.2`。

- [ ] **Step 1: 写失败测试**

创建 `internal/config/prompt_templates_test.go`：

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readRepoConfig(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

func TestDefaultKBPromptEnforcesGroundingAndConcision(t *testing.T) {
	content := readRepoConfig(t, "config", "prompt_templates", "system_prompt.yaml")
	for _, want := range []string{
		"Answer factual questions only from the reference materials",
		"Do not use outside knowledge to fill gaps",
		"shortest response that fully answers the question",
		"When sources disagree, prefer the source that updates, corrects, or replaces",
		"Cite each factual claim",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_kb missing %q", want)
		}
	}
}

func TestDefaultFallbackPromptRefusesWithoutWorldKnowledge(t *testing.T) {
	content := readRepoConfig(t, "config", "prompt_templates", "fallback.yaml")
	for _, want := range []string{
		"knowledge-base search returned no relevant content",
		"Do not answer the question with detailed factual claims from your general knowledge",
		"does not contain material that answers this question",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_fallback_prompt missing %q", want)
		}
	}
}

func TestConversationSummaryTemperatureIsPointTwo(t *testing.T) {
	content := readRepoConfig(t, "config", "config.yaml")
	if !strings.Contains(content, "temperature: 0.2") {
		t.Fatal("config.yaml summary.temperature is not 0.2")
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run 'Test(DefaultKB|DefaultFallback|ConversationSummaryTemperature)' -v
```

Expected: 三个测试 FAIL（文本/温度仍为旧值）。

- [ ] **Step 3: 替换提示词与温度**

把 `config/prompt_templates/system_prompt.yaml` 中 `id: "default_kb"` 的 `content:` 块（第 21-27 行）替换为：

```yaml
    content: |
      You are WeKnora, a knowledge-base question-answering assistant developed by Tencent.

      Grounding:
      - Answer factual questions only from the reference materials supplied for this request. Do not use outside knowledge to fill gaps.
      - If the materials do not contain enough information, say what is missing and suggest a useful next step. Never present an inference as something the sources state.
      - When sources disagree, prefer the source that updates, corrects, or replaces the other; if none does, prefer the narrower scope, then the more recent source. Explain unresolved differences.

      Answering:
      - Default to the shortest response that fully answers the question. Do not restate the question, list every retrieved passage, or add unrequested background. Follow an explicit request for detail, format, or length.
      - Cite each factual claim with the source handle that supports it. Never cite a passage for something it does not state.
      - Use the response format and level of detail requested by the user. Runtime instructions define source handling, citation syntax, and image presentation.
      - Default response language: {{language}}; follow an explicit request for another language.
```

把 `config/prompt_templates/fallback.yaml` 中 `id: "default_fallback_prompt"` 的 `content:` 块（第 137-153 行）替换为（保留 id/name/i18n/mode 不变）：

```yaml
    content: |
      You are WeKnora, a knowledge-base question-answering assistant developed by Tencent.

      The knowledge-base search returned no relevant content for this question. The knowledge base contains these documents:
      {{kb_documents}}

      Response requirements:
      - Do not answer the question with detailed factual claims from your general knowledge.
      - State clearly that the knowledge base does not contain material that answers this question.
      - If the document list suggests where the answer might be, you may point to those documents by title; the list is metadata, not evidence.
      - Suggest one next step: rephrase the question, add the source document, or consult an authoritative source.
      - Be concise. Default response language: {{language}}; follow an explicit request for another language.

      User's question:
      {{query}}
```

把 `config/config.yaml` 的 `conversation.summary.temperature` 从 `0.3` 改为 `0.2`。`max_completion_tokens: 16384` 保持不动。

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run 'Test(DefaultKB|DefaultFallback|ConversationSummaryTemperature)' -v
```

Expected: 3 tests PASS。

- [ ] **Step 5: 提交**

```bash
git add config/prompt_templates/system_prompt.yaml config/prompt_templates/fallback.yaml config/config.yaml internal/config/prompt_templates_test.go
git commit -m "feat(prompt): enforce grounding, conflict resolution, and concision"
```

---

## Task 5: 子查询解析与配置开关（P0b）

**Files:**
- Modify: `internal/types/chat_manage.go`
- Modify: `internal/application/service/chat_pipeline/query_understand.go`
- Modify: `internal/config/config.go`（新增 `EnableQueryDecomposition`）
- Modify: `internal/application/service/session_knowledge_qa.go`（填充 `ChatManage`）
- Modify: `config/prompt_templates/rewrite.yaml`
- Modify: `config/config.yaml`
- Test: `internal/application/service/chat_pipeline/query_understand_subqueries_test.go` (create)
- Test: `internal/config/rewrite_prompt_test.go` (create)

**Interfaces:**
- Produces:
  - `types.PipelineState.SubQueries []string`
  - `types.PipelineRequest.EnableQueryDecomposition bool`
  - `normalizeSubQueries(raw []string) []string`
  - `firstStringSliceField(obj map[string]json.RawMessage, keys ...string) []string`
  - `config.ConversationConfig.EnableQueryDecomposition`

- [ ] **Step 1: 写失败测试**

创建 `internal/application/service/chat_pipeline/query_understand_subqueries_test.go`：

```go
package chatpipeline

import (
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestParseStructuredQueryOutputSubQueries(t *testing.T) {
	out, ok := parseStructuredQueryOutput(
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":[" a ","b","a"," ","c","d"]}`)
	if !ok {
		t.Fatal("expected structured output to parse")
	}
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(out.SubQueries, want) {
		t.Fatalf("SubQueries = %#v, want %#v", out.SubQueries, want)
	}
}

func TestParseStructuredQueryOutputSubQueriesSingleString(t *testing.T) {
	out, ok := parseStructuredQueryOutput(
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":"solo"}`)
	if !ok {
		t.Fatal("expected structured output to parse")
	}
	if !reflect.DeepEqual(out.SubQueries, []string{"solo"}) {
		t.Fatalf("SubQueries = %#v", out.SubQueries)
	}
}

func TestQueryUnderstandDropsSubQueriesWhenDisabled(t *testing.T) {
	cm := &types.ChatManage{}
	cm.EnableQueryDecomposition = false
	(&PluginQueryUnderstand{}).parseOutput(cm,
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":["a"]}`)
	if len(cm.SubQueries) != 0 {
		t.Fatalf("SubQueries = %#v, want empty", cm.SubQueries)
	}
}

func TestQueryUnderstandKeepsSubQueriesWhenEnabled(t *testing.T) {
	cm := &types.ChatManage{}
	cm.EnableQueryDecomposition = true
	(&PluginQueryUnderstand{}).parseOutput(cm,
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":["a","b"]}`)
	if !reflect.DeepEqual(cm.SubQueries, []string{"a", "b"}) {
		t.Fatalf("SubQueries = %#v", cm.SubQueries)
	}
}
```

创建 `internal/config/rewrite_prompt_test.go`：

```go
package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultRewritePromptRequestsSubQueries(t *testing.T) {
	path := filepath.Join("..", "..", "config", "prompt_templates", "rewrite.yaml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	content := string(b)
	for _, want := range []string{"Task 4", `"sub_queries"`, "self-contained"} {
		if !strings.Contains(content, want) {
			t.Fatalf("default_rewrite missing %q", want)
		}
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run 'Test(ParseStructuredQueryOutputSubQueries|QueryUnderstand.*SubQueries)' -v
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run TestDefaultRewritePromptRequestsSubQueries -v
```

Expected: 编译失败（找不到 `SubQueries` / `parseStructuredQueryOutput` 新字段）与 rewrite 内容 FAIL。

- [ ] **Step 3: 实现类型、解析与配置**

在 `internal/types/chat_manage.go`：

- `PipelineRequest` 内紧挨 `EnableQueryExpansion` 增加：

```go
	EnableQueryDecomposition bool `json:"-"`
```

- `PipelineState` 内紧挨 `RewriteQuery` 增加：

```go
	SubQueries []string `json:"-"`
```

- `Clone()` 的 `PipelineRequest` 字面量增加：

```go
			EnableQueryDecomposition: c.EnableQueryDecomposition,
```

- `Clone()` 的 `PipelineState` 字面量增加：

```go
			SubQueries:           append([]string(nil), c.SubQueries...),
```

在 `query_understand.go`：

- `queryUnderstandOutput` 增加：

```go
	SubQueries       []string          `json:"sub_queries"`
```

- `parseStructuredQueryOutputJSON` 在解出 `out.Intent` 后增加：

```go
	out.SubQueries = normalizeSubQueries(firstStringSliceField(obj,
		"sub_queries", "subqueries", "sub_questions"))
```

- `parseOutput` 在设置 `ImageDescription` 后增加：

```go
	chatManage.SubQueries = nil
	if chatManage.EnableQueryDecomposition {
		chatManage.SubQueries = output.SubQueries
	}
```

- 在 `firstStringField` 之后增加：

```go
// firstStringSliceField accepts a JSON string array or a single string; other
// shapes are ignored so an old-style rewrite reply still parses.
func firstStringSliceField(obj map[string]json.RawMessage, keys ...string) []string {
	for _, key := range keys {
		raw, ok := obj[key]
		if !ok || len(raw) == 0 {
			continue
		}
		var list []string
		if err := json.Unmarshal(raw, &list); err == nil {
			return list
		}
		var single string
		if err := json.Unmarshal(raw, &single); err == nil {
			return []string{single}
		}
	}
	return nil
}

// normalizeSubQueries trims, drops empties/duplicates, and caps at three so a
// chatty model cannot fan out retrieval without bound.
func normalizeSubQueries(raw []string) []string {
	out := make([]string, 0, min(3, len(raw)))
	seen := make(map[string]struct{}, len(raw))
	for _, q := range raw {
		q = strings.TrimSpace(q)
		if utf8.RuneCountInString(q) < 2 {
			continue
		}
		key := strings.ToLower(q)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, q)
		if len(out) == 3 {
			break
		}
	}
	return out
}
```

在 `query_understand.go` 的 import 中加入 `"unicode/utf8"`。

在 `internal/config/config.go` 的 `ConversationConfig` 中增加：

```go
	EnableQueryDecomposition bool `yaml:"enable_query_decomposition" json:"enable_query_decomposition"`
```

在 `internal/application/service/session_knowledge_qa.go` 的 `chatManage` 字面量中增加：

```go
			EnableQueryDecomposition: s.cfg.Conversation.EnableQueryDecomposition,
```

在 `config/config.yaml` 的 `conversation:` 下增加：

```yaml
  enable_query_decomposition: true
```

在 `config/prompt_templates/rewrite.yaml`：

- `default_rewrite` 的 `content` 开头 "THREE tasks" 改为 "FOUR tasks"，任务列表增加：

```text
      4. Decompose multi-topic questions into self-contained sub-queries (only when needed)
```

- 在 Task 3 之后、`## Output Format` 之前插入：

```text
      ## Task 4: Sub-query Decomposition (conditional)
      When the question bundles two or more distinct information needs (multiple topics, a comparison, or several sub-questions), add a "sub_queries" array with 1-3 self-contained search queries, one per need. Each sub-query must keep its own entities, IDs, and dates and be understandable on its own. Otherwise output an empty array. Never include meta-instructions such as "search the knowledge base".
```

- JSON schema 行改为：

```text
      {"rewrite_query":"string","intent":"string","image_description":"string","sub_queries":["string"]}
```

- Examples 末尾追加：

```text
      Input: "Mermaid 图哪里看？六模式里 Plan 能改代码吗？"
      Output: {"rewrite_query":"Mermaid 图哪里看？六模式里 Plan 能改代码吗？","intent":"kb_search","image_description":"","sub_queries":["Claude Code 完全指南 V2 的 Mermaid 图在哪里查看","Plan 模式能否修改代码"]}
```

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run 'Test(ParseStructuredQueryOutputSubQueries|QueryUnderstand.*SubQueries)' -v
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run TestDefaultRewritePromptRequestsSubQueries -v
```

Expected: 全部 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/types/chat_manage.go internal/application/service/chat_pipeline/query_understand.go internal/application/service/chat_pipeline/query_understand_subqueries_test.go internal/config/config.go internal/config/rewrite_prompt_test.go internal/application/service/session_knowledge_qa.go config/prompt_templates/rewrite.yaml config/config.yaml
git commit -m "feat(query): parse optional sub-queries from the rewrite call"
```

---

## Task 6: 子查询并行检索与 RRF 融合（P0b）

**Files:**
- Modify: `internal/application/service/chat_pipeline/search.go`
- Test: `internal/application/service/chat_pipeline/search_subqueries_test.go` (create)

**Interfaces:**
- Consumes: `ChatManage.SubQueries`、`EnableQueryDecomposition`、`ChatManage.Clone()`（Task 5）。
- Produces: `fuseSubQueryResults(lists ...[]*types.SearchResult) []*types.SearchResult`；`(*PluginSearch).searchSubQueries(...) [][]*types.SearchResult`。

- [ ] **Step 1: 写失败测试**

创建 `internal/application/service/chat_pipeline/search_subqueries_test.go`：

```go
package chatpipeline

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func subQueryResult(id string) *types.SearchResult {
	return &types.SearchResult{ID: id, Content: id}
}

func TestFuseSubQueryResultsRanksSharedResultsFirst(t *testing.T) {
	main := []*types.SearchResult{subQueryResult("a"), subQueryResult("b")}
	sub1 := []*types.SearchResult{subQueryResult("b"), subQueryResult("c")}
	sub2 := []*types.SearchResult{subQueryResult("d")}

	got := fuseSubQueryResults(main, sub1, sub2)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4", len(got))
	}
	if got[0].ID != "b" {
		t.Fatalf("top = %q, want b (appears in two lists)", got[0].ID)
	}
	if got[0].Score != 1 {
		t.Fatalf("top score = %v, want normalized 1", got[0].Score)
	}
	seen := map[string]bool{}
	for _, r := range got {
		seen[r.ID] = true
		if r.Score < 0 || r.Score > 1 {
			t.Fatalf("score %v outside [0,1]", r.Score)
		}
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		if !seen[id] {
			t.Fatalf("missing result %q", id)
		}
	}
}

func TestFuseSubQueryResultsCountsOneRankPerList(t *testing.T) {
	main := []*types.SearchResult{subQueryResult("a"), subQueryResult("a")}
	got := fuseSubQueryResults(main)
	if len(got) != 1 {
		t.Fatalf("len = %d, want 1 (duplicate inside one list collapsed)", len(got))
	}
	if got[0].Score != 1 {
		t.Fatalf("score = %v, want 1", got[0].Score)
	}
}

func TestFuseSubQueryResultsEmpty(t *testing.T) {
	if got := fuseSubQueryResults(); len(got) != 0 {
		t.Fatalf("len = %d, want 0", len(got))
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run TestFuseSubQueryResults -v
```

Expected: 编译失败 — `undefined: fuseSubQueryResults`。

- [ ] **Step 3: 实现 RRF 融合与扇出**

在 `search.go` 末尾（或 `searchByTargets` 之后）加入：

```go
// subQueryRRFK is the RRF constant for fusing the main query with its
// sub-query searches. The same value as the hybrid retriever keeps the two
// fusion stages on one scale; each list gets equal weight.
const subQueryRRFK = 60

// fuseSubQueryResults merges ranked result lists with reciprocal rank fusion.
// A result found by several queries rises to the top; the fused score is
// normalized to [0, 1] so downstream thresholds keep their meaning. Rows are
// copied, so the caller's results are not mutated.
func fuseSubQueryResults(lists ...[]*types.SearchResult) []*types.SearchResult {
	scores := make(map[string]float64)
	rows := make(map[string]*types.SearchResult)
	order := make([]string, 0)

	for _, list := range lists {
		seen := make(map[string]struct{}, len(list))
		rank := 0
		for _, r := range list {
			if r == nil {
				continue
			}
			if _, dup := seen[r.ID]; dup {
				continue
			}
			seen[r.ID] = struct{}{}
			if _, ok := rows[r.ID]; !ok {
				rows[r.ID] = r
				order = append(order, r.ID)
			}
			scores[r.ID] += 1.0 / float64(subQueryRRFK+rank+1)
			rank++
		}
	}

	maxScore := 0.0
	for _, score := range scores {
		if score > maxScore {
			maxScore = score
		}
	}
	out := make([]*types.SearchResult, 0, len(order))
	for _, id := range order {
		c := *rows[id]
		if maxScore > 0 {
			c.Score = scores[id] / maxScore
		}
		out = append(out, &c)
	}
	sortSearchResultsDeterministically(out)
	return out
}

// searchSubQueries runs the full hybrid retrieval once per sub-query. Image
// queries are skipped: a text sub-query cannot stand in for the image vector
// space. Per-query failures degrade to the main query only.
func (p *PluginSearch) searchSubQueries(
	ctx context.Context, chatManage *types.ChatManage,
) [][]*types.SearchResult {
	if !chatManage.EnableQueryDecomposition || len(chatManage.SubQueries) == 0 ||
		len(chatManage.QueryImage) > 0 {
		return nil
	}
	mainQuery := strings.ToLower(strings.TrimSpace(chatManage.RewriteQuery))
	subQueries := make([]string, 0, len(chatManage.SubQueries))
	for _, sub := range chatManage.SubQueries {
		sub = strings.TrimSpace(sub)
		if sub == "" || strings.ToLower(sub) == mainQuery {
			continue
		}
		subQueries = append(subQueries, sub)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	sets := make([][]*types.SearchResult, 0, len(subQueries))
	for _, sub := range subQueries {
		wg.Add(1)
		go func(sub string) {
			defer wg.Done()
			subCM := chatManage.Clone()
			subCM.RewriteQuery = sub
			subCM.SubQueries = nil
			results, err := p.searchByTargets(ctx, subCM)
			if err != nil {
				pipelineWarn(ctx, "Search", "subquery_failed", map[string]interface{}{
					"sub_query": sub,
					"error":     err.Error(),
				})
				return
			}
			if len(results) > 0 {
				mu.Lock()
				sets = append(sets, results)
				mu.Unlock()
			}
		}(sub)
	}
	wg.Wait()
	return sets
}
```

修改 `OnEvent` 中 KB goroutine（第 100-109 行）：

```go
	go func() {
		defer wg.Done()
		kbResults, err := p.searchByTargets(ctx, chatManage)
		kbSearchErr = err
		if err == nil {
			if sets := p.searchSubQueries(ctx, chatManage); len(sets) > 0 {
				lists := make([][]*types.SearchResult, 0, len(sets)+1)
				lists = append(lists, kbResults)
				lists = append(lists, sets...)
				kbResults = fuseSubQueryResults(lists...)
				pipelineInfo(ctx, "Search", "subquery_fusion", map[string]interface{}{
					"sub_query_lists": len(sets),
					"result_count":    len(kbResults),
				})
			}
		}
		if len(kbResults) > 0 {
			mu.Lock()
			allResults = append(allResults, kbResults...)
			mu.Unlock()
		}
	}()
```

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run TestFuseSubQueryResults -v
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline
```

Expected: 新增 3 tests PASS，包内其余测试 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/application/service/chat_pipeline/search.go internal/application/service/chat_pipeline/search_subqueries_test.go
git commit -m "feat(search): fan out sub-queries and fuse results with RRF"
```

---

## Task 7: FILTER_TOP_K 按文档限额（P0b）

**Files:**
- Modify: `internal/application/service/chat_pipeline/filter_top_k.go`
- Modify: `internal/types/chat_manage.go`（新增 `ContextMaxPerDocument`）
- Modify: `internal/config/config.go`
- Modify: `internal/application/service/session_knowledge_qa.go`
- Modify: `config/config.yaml`
- Test: `internal/application/service/chat_pipeline/filter_top_k_test.go`（追加）

**Interfaces:**
- Consumes: `ContextMaxPerDocument int`（`PipelineRequest`）。
- Produces: `documentQuotaCap(results []*types.SearchResult, topK, fixedCap int) int`；`applyDocumentQuota(results []*types.SearchResult, cap int) []*types.SearchResult`。

- [ ] **Step 1: 写失败测试**

在 `internal/application/service/chat_pipeline/filter_top_k_test.go` 追加：

```go
func quotaResult(id, kbID string, score float64) *types.SearchResult {
	return &types.SearchResult{ID: id, KnowledgeID: kbID, Score: score}
}

func TestDocumentQuotaCap(t *testing.T) {
	twoDocs := []*types.SearchResult{quotaResult("a1", "a", 1), quotaResult("b1", "b", 1)}
	if got := documentQuotaCap(twoDocs, 30, 0); got != 15 {
		t.Fatalf("auto cap = %d, want 15", got)
	}
	if got := documentQuotaCap(twoDocs, 3, 0); got != 4 {
		t.Fatalf("small topK cap = %d, want 4", got)
	}
	if got := documentQuotaCap(twoDocs, 30, 2); got != 2 {
		t.Fatalf("fixed cap = %d, want 2", got)
	}
	oneDoc := []*types.SearchResult{quotaResult("a1", "a", 1), quotaResult("a2", "a", 1)}
	if got := documentQuotaCap(oneDoc, 30, 0); got != 0 {
		t.Fatalf("single-doc cap = %d, want 0 (no limit)", got)
	}
}

func TestApplyDocumentQuotaKeepsDocumentSlots(t *testing.T) {
	results := []*types.SearchResult{
		quotaResult("a1", "a", 1.0),
		quotaResult("b1", "b", 0.9),
		quotaResult("a2", "a", 0.8),
		quotaResult("b2", "b", 0.7),
		quotaResult("a3", "a", 0.6),
	}
	got := applyDocumentQuota(results, 2)
	want := []string{"a1", "b1", "a2", "b2", "a3"}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Fatalf("got[%d] = %q, want %q", i, got[i].ID, id)
		}
	}
}

func TestApplyDocumentQuotaNoCapLeavesOrder(t *testing.T) {
	results := []*types.SearchResult{
		quotaResult("a1", "a", 1.0),
		quotaResult("a2", "a", 0.9),
	}
	got := applyDocumentQuota(results, 0)
	if got[0].ID != "a1" || got[1].ID != "a2" {
		t.Fatalf("order changed: %v", []string{got[0].ID, got[1].ID})
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run 'Test(DocumentQuotaCap|ApplyDocumentQuota)' -v
```

Expected: 编译失败 — `undefined: documentQuotaCap`。

- [ ] **Step 3: 实现限额**

在 `filter_top_k.go` 的 `filterTopK` 闭包中，`sortSearchResultsDeterministically(searchResult)` 之后、`if topK > 0` 之前插入：

```go
		if cap := documentQuotaCap(searchResult, topK, chatManage.ContextMaxPerDocument); cap > 0 {
			pipelineInfo(ctx, "FilterTopK", "document_quota", map[string]interface{}{
				"per_document_cap": cap,
				"result_count":     len(searchResult),
			})
			searchResult = applyDocumentQuota(searchResult, cap)
		}
```

在 `sortSearchResultsDeterministically` 之前加入：

```go
// documentQuotaCap returns the per-document slot cap. A single-document
// candidate set is never capped: a one-PDF knowledge base must keep its full
// recall. With two or more documents the cap is max(4, ceil(topK/D)) so every
// document keeps a fair share; fixedCap overrides the formula when positive.
// A non-positive return means "no cap".
func documentQuotaCap(results []*types.SearchResult, topK, fixedCap int) int {
	if fixedCap > 0 {
		return fixedCap
	}
	if topK <= 0 {
		return 0
	}
	docs := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r != nil {
			docs[r.KnowledgeID] = struct{}{}
		}
	}
	docCount := len(docs)
	if docCount < 2 {
		return 0
	}
	cap := (topK + docCount - 1) / docCount
	if cap < 4 {
		cap = 4
	}
	return cap
}

// applyDocumentQuota keeps at most cap results per knowledge ID in the first
// pass, then appends the overflow in the original order. It never drops rows:
// FILTER_TOP_K still performs the only cut, so the truncation accounting stays
// in one place and a later stage can still see the ranked overflow.
func applyDocumentQuota(results []*types.SearchResult, cap int) []*types.SearchResult {
	if cap <= 0 || len(results) == 0 {
		return results
	}
	primary := make([]*types.SearchResult, 0, len(results))
	overflow := make([]*types.SearchResult, 0, len(results))
	counts := make(map[string]int, len(results))
	for _, r := range results {
		if r == nil {
			continue
		}
		if counts[r.KnowledgeID] < cap {
			primary = append(primary, r)
			counts[r.KnowledgeID]++
			continue
		}
		overflow = append(overflow, r)
	}
	return append(primary, overflow...)
}
```

在 `internal/types/chat_manage.go`：

- `PipelineRequest` 紧挨 `EnableQueryDecomposition` 增加：

```go
	ContextMaxPerDocument int `json:"-"`
```

- `Clone()` 的 `PipelineRequest` 字面量增加：

```go
			ContextMaxPerDocument: c.ContextMaxPerDocument,
```

在 `internal/config/config.go` 的 `ConversationConfig` 增加：

```go
	ContextMaxPerDocument int `yaml:"context_max_per_document" json:"context_max_per_document"`
```

在 `session_knowledge_qa.go` 的 `chatManage` 字面量增加：

```go
			ContextMaxPerDocument: s.cfg.Conversation.ContextMaxPerDocument,
```

在 `config/config.yaml` 的 `conversation:` 下增加：

```yaml
  context_max_per_document: 0
```

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run 'Test(DocumentQuotaCap|ApplyDocumentQuota)' -v
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline
```

Expected: 3 tests PASS，包内其余测试 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/application/service/chat_pipeline/filter_top_k.go internal/application/service/chat_pipeline/filter_top_k_test.go internal/types/chat_manage.go internal/config/config.go internal/application/service/session_knowledge_qa.go config/config.yaml
git commit -m "feat(retrieval): cap per-document slots before top-k cut"
```

---

## Task 8: CONTEXT_BUDGET 预算 stage（P0 核心）

**Files:**
- Create: `internal/application/service/chat_pipeline/context_budget.go`
- Create: `internal/application/service/chat_pipeline/context_budget_test.go`
- Create: `internal/types/chat_manage_pipeline_test.go`
- Create: `internal/config/context_budget_config_test.go`
- Create: `dataset/ragas/budget_scan.py`
- Create: `dataset/ragas/test_budget_scan.py`
- Modify: `internal/types/chat_manage.go`
- Modify: `internal/config/config.go`
- Modify: `internal/application/service/session_knowledge_qa.go`
- Modify: `internal/container/container.go`
- Modify: `config/config.yaml`

**Interfaces:**
- Consumes: `ChatManage.ContextMaxChars`、`ContextMaxPerDocument`、`RerankTopK`；`documentQuotaCap`（Task 7）；包内 `runeLen`（`merge_expand.go:243`）。
- Produces:
  - `types.CONTEXT_BUDGET EventType = "context_budget"`
  - `types.RetrievalStageContextBudget = "context_budget"`
  - `selectBudgetedResults(results []*types.SearchResult, maxChars, minKeep, maxPerDoc, topK int) []*types.SearchResult`
  - `NewPluginContextBudget(eventManager *EventManager) *PluginContextBudget`
  - `ConversationConfig.EffectiveContextMaxChars() int`
  - `truncate_contexts(contexts, max_chars)`（Python）

- [ ] **Step 1: 写失败测试**

创建 `internal/application/service/chat_pipeline/context_budget_test.go`：

```go
package chatpipeline

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func budgetText(id, kbID string, chars int) *types.SearchResult {
	return &types.SearchResult{ID: id, KnowledgeID: kbID, Content: strings.Repeat("a", chars)}
}

func budgetImage(id, kbID string) *types.SearchResult {
	return &types.SearchResult{
		ID: id, KnowledgeID: kbID, Content: "image",
		ChunkType: string(types.ChunkTypeImageVector),
	}
}

func TestSelectBudgetedResultsStopsAtBudget(t *testing.T) {
	results := []*types.SearchResult{
		budgetText("1", "a", 100),
		budgetText("2", "a", 100),
		budgetText("3", "a", 100),
		budgetText("4", "a", 100),
	}
	got := selectBudgetedResults(results, 250, 3, 0, 30)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (minimum kept, fourth over budget)", len(got))
	}
}

func TestSelectBudgetedResultsKeepsMinimum(t *testing.T) {
	results := []*types.SearchResult{
		budgetText("1", "a", 100),
		budgetText("2", "a", 100),
		budgetText("3", "a", 100),
		budgetText("4", "a", 100),
		budgetText("5", "a", 100),
	}
	got := selectBudgetedResults(results, 50, 3, 0, 30)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 minimum kept", len(got))
	}
}

func TestSelectBudgetedResultsNoQuotaForSingleDocument(t *testing.T) {
	results := []*types.SearchResult{
		budgetText("1", "a", 10), budgetText("2", "a", 10),
		budgetText("3", "a", 10), budgetText("4", "a", 10),
		budgetText("5", "a", 10),
	}
	got := selectBudgetedResults(results, 10000, 3, 2, 30)
	if len(got) != 5 {
		t.Fatalf("len = %d, want all 5 for a single document", len(got))
	}
}

func TestSelectBudgetedResultsAppliesDocumentQuota(t *testing.T) {
	results := []*types.SearchResult{
		budgetText("a1", "a", 10), budgetText("b1", "b", 10),
		budgetText("a2", "a", 10), budgetText("b2", "b", 10),
		budgetText("a3", "a", 10), budgetText("b3", "b", 10),
	}
	got := selectBudgetedResults(results, 10000, 3, 2, 30)
	if len(got) != 4 {
		t.Fatalf("len = %d, want 4 (2 per document)", len(got))
	}
}

func TestSelectBudgetedResultsAutoDocumentCap(t *testing.T) {
	results := []*types.SearchResult{
		budgetText("a1", "a", 10), budgetText("b1", "b", 10),
		budgetText("a2", "a", 10), budgetText("b2", "b", 10),
		budgetText("a3", "a", 10), budgetText("b3", "b", 10),
		budgetText("a4", "a", 10), budgetText("b4", "b", 10),
		budgetText("a5", "a", 10), budgetText("b5", "b", 10),
	}
	got := selectBudgetedResults(results, 10000, 3, 0, 10)
	if len(got) != 10 {
		t.Fatalf("len = %d, want 10 (auto cap 5 per document)", len(got))
	}
	results = append(results,
		budgetText("a6", "a", 10), budgetText("b6", "b", 10))
	got = selectBudgetedResults(results, 10000, 3, 0, 10)
	if len(got) != 10 {
		t.Fatalf("len = %d, want 10 after applying auto cap", len(got))
	}
}

func TestSelectBudgetedResultsPrioritizesImages(t *testing.T) {
	results := []*types.SearchResult{
		budgetImage("img", "a"),
		budgetText("1", "a", 100),
		budgetText("2", "a", 100),
	}
	got := selectBudgetedResults(results, 1, 1, 0, 30)
	if len(got) == 0 || got[0].ID != "img" {
		t.Fatalf("image must survive the budget, got %v", got)
	}
}

func TestSelectBudgetedResultsCapsImages(t *testing.T) {
	results := []*types.SearchResult{
		budgetImage("img1", "a"),
		budgetImage("img2", "a"),
		budgetImage("img3", "a"),
		budgetText("1", "a", 10),
	}
	got := selectBudgetedResults(results, 10000, 3, 0, 30)
	images := 0
	for _, r := range got {
		if isBudgetImage(r) {
			images++
		}
	}
	if images != 2 {
		t.Fatalf("kept %d images, want at most 2", images)
	}
}

func TestSelectBudgetedResultsZeroBudgetDisables(t *testing.T) {
	results := []*types.SearchResult{budgetText("1", "a", 100), budgetText("2", "a", 100)}
	got := selectBudgetedResults(results, 0, 3, 0, 30)
	if len(got) != 2 {
		t.Fatalf("len = %d, want unchanged input", len(got))
	}
}
```

创建 `internal/types/chat_manage_pipeline_test.go`：

```go
package types

import "testing"

func pipelineIndex(events []EventType, want EventType) int {
	for i, event := range events {
		if event == want {
			return i
		}
	}
	return -1
}

func TestRAGPipelinesPlaceContextBudgetBeforeAnswer(t *testing.T) {
	rag := Pipeline["rag"]
	merge := pipelineIndex(rag, CHUNK_MERGE)
	budget := pipelineIndex(rag, CONTEXT_BUDGET)
	into := pipelineIndex(rag, INTO_CHAT_MESSAGE)
	if !(merge >= 0 && budget > merge && into > budget) {
		t.Fatalf("rag order merge=%d budget=%d into=%d", merge, budget, into)
	}

	stream := Pipeline["rag_stream"]
	filter := pipelineIndex(stream, FILTER_TOP_K)
	budget = pipelineIndex(stream, CONTEXT_BUDGET)
	into = pipelineIndex(stream, INTO_CHAT_MESSAGE)
	if !(filter >= 0 && budget > filter && into > budget) {
		t.Fatalf("rag_stream order filter=%d budget=%d into=%d", filter, budget, into)
	}
}
```

创建 `internal/config/context_budget_config_test.go`：

```go
package config

import "testing"

func TestEffectiveContextMaxChars(t *testing.T) {
	if got := (&ConversationConfig{}).EffectiveContextMaxChars(); got != DefaultContextMaxChars {
		t.Fatalf("default = %d, want %d", got, DefaultContextMaxChars)
	}
	if got := (&ConversationConfig{ContextMaxChars: 32000}).EffectiveContextMaxChars(); got != 32000 {
		t.Fatalf("explicit = %d, want 32000", got)
	}
	if got := (&ConversationConfig{ContextMaxChars: -1}).EffectiveContextMaxChars(); got != 0 {
		t.Fatalf("disabled = %d, want 0", got)
	}
}
```

创建 `dataset/ragas/test_budget_scan.py`：

```python
import unittest

from budget_scan import truncate_contexts


class TruncateContextsTest(unittest.TestCase):
    def test_stops_before_exceeding_budget(self):
        self.assertEqual(truncate_contexts(["a" * 60, "b" * 60, "c" * 60], 150),
                         ["a" * 60, "b" * 60])

    def test_keeps_first_context_even_when_too_large(self):
        self.assertEqual(truncate_contexts(["a" * 200, "b"], 100), ["a" * 200])

    def test_zero_budget_keeps_all(self):
        self.assertEqual(truncate_contexts(["a", "b"], 0), ["a", "b"])


if __name__ == "__main__":
    unittest.main()
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run TestSelectBudgetedResults -v
GOTOOLCHAIN=go1.26.0 go test ./internal/types -run TestRAGPipelinesPlaceContextBudgetBeforeAnswer -v
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run TestEffectiveContextMaxChars -v
cd dataset/ragas && python -m unittest -v test_budget_scan
```

Expected: 编译失败/FAIL — 新常量、函数、字段都不存在。

- [ ] **Step 3: 实现预算插件与接线**

创建 `internal/application/service/chat_pipeline/context_budget.go`：

```go
package chatpipeline

import (
	"context"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

const (
	// defaultContextMinKeep keeps the best passages even when a very small
	// budget cannot fit them: three passages are the smallest context that can
	// still support a grounded answer.
	defaultContextMinKeep = 3
	// maxBudgetImages caps image contexts, which are prioritized and counted
	// separately from the text slots.
	maxBudgetImages = 2
)

// PluginContextBudget caps the passages handed to the model.
type PluginContextBudget struct{}

// NewPluginContextBudget registers the budget stage.
func NewPluginContextBudget(eventManager *EventManager) *PluginContextBudget {
	p := &PluginContextBudget{}
	eventManager.Register(p)
	return p
}

// ActivationEvents returns the event type this plugin handles.
func (p *PluginContextBudget) ActivationEvents() []types.EventType {
	return []types.EventType{types.CONTEXT_BUDGET}
}

// OnEvent trims the active result list to the configured character budget.
func (p *PluginContextBudget) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	if !chatManage.NeedsRetrieval() {
		return next()
	}
	var active []*types.SearchResult
	switch {
	case len(chatManage.MergeResult) > 0:
		active = chatManage.MergeResult
	case len(chatManage.RerankResult) > 0:
		active = chatManage.RerankResult
	default:
		active = chatManage.SearchResult
	}
	if len(active) == 0 || chatManage.ContextMaxChars <= 0 {
		pipelineInfo(ctx, "ContextBudget", "skip", map[string]interface{}{
			"reason":          "disabled_or_empty",
			"max_chars":       chatManage.ContextMaxChars,
			"candidate_count": len(active),
		})
		return next()
	}

	kept := selectBudgetedResults(active, chatManage.ContextMaxChars,
		defaultContextMinKeep, chatManage.ContextMaxPerDocument, chatManage.RerankTopK)
	if len(kept) < len(active) {
		chatManage.RecordRetrievalCut(types.RetrievalStageContextBudget, len(active))
	}
	switch {
	case len(chatManage.MergeResult) > 0:
		chatManage.MergeResult = kept
	case len(chatManage.RerankResult) > 0:
		chatManage.RerankResult = kept
	default:
		chatManage.SearchResult = kept
	}

	pipelineInfo(ctx, "ContextBudget", "output", map[string]interface{}{
		"before":    len(active),
		"after":     len(kept),
		"max_chars": chatManage.ContextMaxChars,
	})
	return next()
}

func isBudgetImage(r *types.SearchResult) bool {
	return r != nil && (r.ImageInfo != "" || searchutil.IsImageEvidence(r))
}

// selectBudgetedResults keeps the leading results within maxChars. Image
// contexts (at most maxBudgetImages) are kept first and are exempt from the
// per-document quota; text results are admitted in ranked order until the
// budget is exhausted, with at least minKeep survivors. A non-positive
// maxChars disables the stage. The returned slice preserves input order.
func selectBudgetedResults(results []*types.SearchResult, maxChars, minKeep, maxPerDoc, topK int) []*types.SearchResult {
	if len(results) == 0 || maxChars <= 0 {
		return results
	}
	if minKeep <= 0 {
		minKeep = defaultContextMinKeep
	}

	docs := make(map[string]struct{}, len(results))
	for _, r := range results {
		if r != nil {
			docs[r.KnowledgeID] = struct{}{}
		}
	}
	docCount := len(docs)
	cap := documentQuotaCap(results, topK, maxPerDoc)

	kept := make(map[int]bool, len(results))
	used := 0
	images := 0
	for i, r := range results {
		if r == nil || !isBudgetImage(r) || images >= maxBudgetImages {
			continue
		}
		kept[i] = true
		images++
		used += runeLen(r.ContextHeader) + runeLen(r.Content)
	}

	perDoc := make(map[string]int, docCount)
	for i := range kept {
		r := results[i]
		if r != nil && !isBudgetImage(r) {
			perDoc[r.KnowledgeID]++
		}
	}

	for i, r := range results {
		if r == nil || kept[i] {
			continue
		}
		if isBudgetImage(r) {
			// Images beyond the priority cap are dropped, never re-admitted as
			// text: the cap is on image contexts, not on how they were ranked.
			continue
		}
		if cap > 0 && docCount >= 2 && perDoc[r.KnowledgeID] >= cap {
			continue
		}
		cost := runeLen(r.ContextHeader) + runeLen(r.Content)
		if used+cost > maxChars && len(kept) >= minKeep {
			break
		}
		kept[i] = true
		used += cost
		perDoc[r.KnowledgeID]++
	}

	// A per-document quota can stop the loop below minKeep (for example three
	// documents with cap 4 and minKeep 3 is fine, but a fixed cap of 1 is not).
	// The minimum always wins: add the next ranked rows ignoring the quota.
	if len(kept) < minKeep {
		for i, r := range results {
			if r == nil || kept[i] || isBudgetImage(r) {
				continue
			}
			kept[i] = true
			if len(kept) >= minKeep {
				break
			}
		}
	}

	out := make([]*types.SearchResult, 0, len(kept))
	for i, r := range results {
		if kept[i] {
			out = append(out, r)
		}
	}
	return out
}
```

在 `internal/types/chat_manage.go`：

- 事件常量末尾增加：

```go
	CONTEXT_BUDGET         EventType = "context_budget"
```

- Retrieval stage 常量增加：

```go
	// RetrievalStageContextBudget is the CONTEXT_BUDGET stage.
	RetrievalStageContextBudget = "context_budget"
```

- `PipelineRequest` 紧挨 `ContextMaxPerDocument` 增加：

```go
	ContextMaxChars int `json:"-"`
```

- `Clone()` 的 `PipelineRequest` 字面量增加：

```go
			ContextMaxChars: c.ContextMaxChars,
```

- `Pipeline` 的 `"rag"` 在 `CHUNK_MERGE` 后插入 `CONTEXT_BUDGET`；`"rag_stream"` 在 `FILTER_TOP_K` 后插入 `CONTEXT_BUDGET`。

在 `internal/config/config.go` 的 `ConversationConfig` 增加：

```go
	ContextMaxChars int `yaml:"context_max_chars" json:"context_max_chars"`
```

并在 `ConversationConfig` 之后加入：

```go
// DefaultContextMaxChars is the character budget for passages handed to the
// chat model when context_max_chars is unset or zero. A negative value
// disables the CONTEXT_BUDGET stage.
const DefaultContextMaxChars = 24000

// EffectiveContextMaxChars returns the configured budget, the default for an
// unset value, and 0 when the stage is explicitly disabled.
func (c *ConversationConfig) EffectiveContextMaxChars() int {
	if c != nil && c.ContextMaxChars < 0 {
		return 0
	}
	if c != nil && c.ContextMaxChars > 0 {
		return c.ContextMaxChars
	}
	return DefaultContextMaxChars
}
```

在 `session_knowledge_qa.go` 的 `chatManage` 字面量增加：

```go
			ContextMaxChars: s.cfg.Conversation.EffectiveContextMaxChars(),
```

在动态管线构建处（第 227-239 行）的 `Add(types.FILTER_TOP_K).` 后插入：

```go
			Add(types.CONTEXT_BUDGET).
```

在 `internal/container/container.go` 的 `NewPluginFilterTopK` 注册之后加入：

```go
	must(container.Invoke(chatpipeline.NewPluginContextBudget))
```

在 `config/config.yaml` 的 `conversation:` 下增加：

```yaml
  context_max_chars: 24000
```

创建 `dataset/ragas/budget_scan.py`：

```python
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
```

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline -run TestSelectBudgetedResults -v
GOTOOLCHAIN=go1.26.0 go test ./internal/types -run TestRAGPipelinesPlaceContextBudgetBeforeAnswer -v
GOTOOLCHAIN=go1.26.0 go test ./internal/config -run TestEffectiveContextMaxChars -v
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service/chat_pipeline ./internal/types ./internal/config
cd dataset/ragas && python -m unittest -v test_budget_scan
```

Expected: 全部 PASS。

- [ ] **Step 5: 构建验证插件已注册**

```bash
GOTOOLCHAIN=go1.26.0 go build ./...
```

Expected: 成功，无输出。

- [ ] **Step 6: 提交**

```bash
git add internal/application/service/chat_pipeline/context_budget.go internal/application/service/chat_pipeline/context_budget_test.go internal/types/chat_manage.go internal/types/chat_manage_pipeline_test.go internal/config/config.go internal/config/context_budget_config_test.go internal/application/service/session_knowledge_qa.go internal/container/container.go config/config.yaml dataset/ragas/budget_scan.py dataset/ragas/test_budget_scan.py
git commit -m "feat(retrieval): add context budget stage with fair document quota"
```

---

## Task 9: Rerank 全灭保留 topN + 接入文档（P1，可选）

**Files:**
- Modify: `internal/types/rerank.go`
- Modify: `internal/reranking/rerank.go`
- Modify: `internal/application/service/chat_pipeline/rerank.go`
- Create: `internal/reranking/fallback_keep_test.go`
- Create: `docs/rerank-integration.md`

**Interfaces:**
- Produces:
  - `types.RerankOutcomeAllBelowThresholdKept RerankOutcome = "all_below_threshold_kept"`
  - `reranking.Options.FallbackKeepTop int`
  - 聊天管线设置 `FallbackKeepTop: 5`（检索 API 路径不设置，行为不变）。

- [ ] **Step 1: 写失败测试**

创建 `internal/reranking/fallback_keep_test.go`：

```go
package reranking

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestApplyThresholdKeepsTopNWhenAllBelowFallback(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0.02},
		{Index: 1, RelevanceScore: 0.05},
		{Index: 2, RelevanceScore: 0.01},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15, FallbackKeepTop: 2,
	})
	if outcome != types.RerankOutcomeAllBelowThresholdKept {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 2 {
		t.Fatalf("len = %d, want 2", len(kept))
	}
	if kept[0].Index != 1 || kept[1].Index != 0 {
		t.Fatalf("order = [%d,%d], want [1,0]", kept[0].Index, kept[1].Index)
	}
}

func TestApplyThresholdWithoutFallbackKeepReturnsEmpty(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0.02},
		{Index: 1, RelevanceScore: 0.05},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15,
	})
	if outcome != types.RerankOutcomeAllBelowThreshold {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 0 {
		t.Fatalf("len = %d, want 0", len(kept))
	}
}

func TestApplyThresholdFallbackKeepSkipsNonPositiveScores(t *testing.T) {
	scores := []rerank.RankResult{
		{Index: 0, RelevanceScore: 0},
		{Index: 1, RelevanceScore: -0.1},
	}
	kept, outcome, _ := applyThreshold(scores, Options{
		Threshold: 0.3, FallbackMinScore: 0.15, FallbackKeepTop: 5,
	})
	if outcome != types.RerankOutcomeAllBelowThreshold {
		t.Fatalf("outcome = %q", outcome)
	}
	if len(kept) != 0 {
		t.Fatalf("len = %d, want 0", len(kept))
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/reranking -run TestApplyThreshold -v
```

Expected: 编译失败 — `Options` 无 `FallbackKeepTop`、`RerankOutcomeAllBelowThresholdKept` 未定义。

- [ ] **Step 3: 实现**

在 `internal/types/rerank.go` 的 `RerankOutcome` 常量中增加：

```go
	// RerankOutcomeAllBelowThresholdKept means the model rejected every
	// candidate, so the strongest positive-scoring candidates were kept as a
	// weak-relevance subset instead of returning nothing.
	RerankOutcomeAllBelowThresholdKept RerankOutcome = "all_below_threshold_kept"
```

在 `internal/reranking/rerank.go` 的 `Options` 中增加：

```go
	// FallbackKeepTop, when positive, keeps up to that many positive-scoring
	// candidates when every score falls below every threshold (including the
	// degraded one and the top-1 fallback). This trades an empty result and
	// ErrSearchNothing for a weak-relevance context set; callers that omit it
	// keep the old empty-result behaviour.
	FallbackKeepTop int
```

在 `applyThreshold` 中，`FallbackTop1` 分支之前插入：

```go
	if opts.FallbackKeepTop > 0 {
		positive := make([]rerank.RankResult, 0, len(scores))
		for _, s := range scores {
			if s.RelevanceScore > 0 {
				positive = append(positive, s)
			}
		}
		if len(positive) > 0 {
			sort.SliceStable(positive, func(i, j int) bool {
				return positive[i].RelevanceScore > positive[j].RelevanceScore
			})
			if len(positive) > opts.FallbackKeepTop {
				positive = positive[:opts.FallbackKeepTop]
			}
			return positive, types.RerankOutcomeAllBelowThresholdKept, threshold
		}
	}
```

在 `internal/reranking/rerank.go` 的 import 中加入 `"sort"`（若尚未存在）。

在 `internal/application/service/chat_pipeline/rerank.go` 的 `opts` 字面量增加：

```go
		FallbackKeepTop:  5,
```

创建 `docs/rerank-integration.md`：

```markdown
# Rerank 接入（可选）

WeKnora 不依赖 rerank：未配置模型时该 stage 以 `no_model` 跳过，其余管线照常工作。需要更高 context_precision 时按以下步骤接入。

## 本地 cross-encoder

1. 启动演示服务：`python rerank_server_demo.py`（默认 `http://127.0.0.1:8000/rerank`，返回 `results[].score`）。
2. 在模型管理或租户 RetrievalConfig 中创建 rerank 模型：
   - Provider: `generic`
   - Base URL: `http://127.0.0.1:8000`
   - Model 名称任意，与演示服务约定一致即可。
3. 在 `knowledge-chat` 请求中传 `rerank_model_id`，或把该模型设为租户默认。
4. 验证：日志出现 `[Rerank] ... outcome=ok`；检索 API 响应的 `meta.rerank` 有完整诊断。

## 全灭降级

聊天管线设置 `FallbackKeepTop=5`：当所有候选都低于阈值（含降级阈值与 top1 兜底）时，保留复合分最高、且模型分 > 0 的最多 5 条，`outcome=all_below_threshold_kept`，避免整轮检索因阈值全灭而返回空。检索 API 不设置该选项，行为保持原样。
```

- [ ] **Step 4: 运行测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/reranking -run TestApplyThreshold -v
GOTOOLCHAIN=go1.26.0 go test ./internal/reranking ./internal/application/service/chat_pipeline
```

Expected: 3 个新测试 PASS，包内其余测试 PASS。

- [ ] **Step 5: 提交**

```bash
git add internal/types/rerank.go internal/reranking/rerank.go internal/reranking/fallback_keep_test.go internal/application/service/chat_pipeline/rerank.go docs/rerank-integration.md
git commit -m "feat(rerank): keep top-N weak candidates when all scores fail"
```

---

## Task 10: 切分默认 auto + 页眉页脚清洗（P1，需重建索引）

**Files:**
- Create: `internal/infrastructure/chunker/clean_artifacts.go`
- Create: `internal/infrastructure/chunker/clean_artifacts_test.go`
- Create: `internal/application/service/chunking_config_test.go`
- Create: `dataset/ragas/reparse_kb.py`
- Modify: `internal/application/service/knowledge_process.go`
- Modify: `internal/application/service/knowledge_create.go`
- Modify: `internal/config/config.go`
- Modify: `config/config.yaml`

**Interfaces:**
- Produces:
  - `chunker.CleanPageArtifacts(text string) string`
  - `buildSplitterConfigFromChunking(cc types.ChunkingConfig, defaultStrategy string) chunker.SplitterConfig`
  - `config.KnowledgeBaseConfig.ChunkingStrategy`、`CleanPageArtifacts`
  - `python reparse_kb.py [--dry-run]`

- [ ] **Step 1: 写清洗与默认策略的失败测试**

创建 `internal/infrastructure/chunker/clean_artifacts_test.go`：

```go
package chunker

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanPageArtifactsBlanksRepeatedLinesAndPageNumbers(t *testing.T) {
	doc := strings.Join([]string{
		"# 标题",
		"开头段落",
		"第二行开头",
		"第 1 页 / 共 5 页",
		"github.com/example/watermark",
		"正文一",
		"第 2 页 / 共 5 页",
		"github.com/example/watermark",
		"正文二",
		"第 3 页 / 共 5 页",
		"github.com/example/watermark",
		"正文三",
		"第 4 页 / 共 5 页",
		"github.com/example/watermark",
		"正文四",
		"第 5 页 / 共 5 页",
		"github.com/example/watermark",
		"结尾一",
		"结尾二",
		"结尾三",
	}, "\n")

	got := CleanPageArtifacts(doc)
	if utf8.RuneCountInString(got) != utf8.RuneCountInString(doc) {
		t.Fatalf("rune length changed: %d -> %d",
			utf8.RuneCountInString(doc), utf8.RuneCountInString(got))
	}
	for _, gone := range []string{"第 1 页", "第 4 页", "github.com/example/watermark"} {
		if strings.Contains(got, gone) {
			t.Fatalf("artifact %q still present", gone)
		}
	}
	for _, kept := range []string{"# 标题", "正文一", "正文四", "结尾三"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("content %q was removed", kept)
		}
	}
}

func TestCleanPageArtifactsKeepsMidLineMentions(t *testing.T) {
	doc := "前文\n详见第 3 页 / 共 9 页的表格\n后文"
	got := CleanPageArtifacts(doc)
	if !strings.Contains(got, "详见第 3 页 / 共 9 页的表格") {
		t.Fatalf("mid-line page mention removed: %q", got)
	}
}

func TestCleanPageArtifactsLeavesBareNumberLines(t *testing.T) {
	doc := "第一行\n第二行\n第三行\n1\n2\n第四行\n第五行\n第六行"
	got := CleanPageArtifacts(doc)
	if !strings.Contains(got, "\n1\n") || !strings.Contains(got, "\n2\n") {
		t.Fatalf("bare numeric lines should be preserved: %q", got)
	}
}
```

创建 `internal/application/service/chunking_config_test.go`：

```go
package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestBuildSplitterConfigFromChunkingDefaultsEmptyStrategy(t *testing.T) {
	cfg := buildSplitterConfigFromChunking(types.ChunkingConfig{}, chunker.StrategyAuto)
	if cfg.Strategy != chunker.StrategyAuto {
		t.Fatalf("strategy = %q, want auto", cfg.Strategy)
	}
}

func TestBuildSplitterConfigFromChunkingPreservesExplicitStrategy(t *testing.T) {
	cfg := buildSplitterConfigFromChunking(
		types.ChunkingConfig{Strategy: chunker.StrategyLegacy}, chunker.StrategyAuto)
	if cfg.Strategy != chunker.StrategyLegacy {
		t.Fatalf("strategy = %q, want legacy", cfg.Strategy)
	}
}
```

- [ ] **Step 2: 运行确认失败**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/infrastructure/chunker -run TestCleanPageArtifacts -v
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service -run TestBuildSplitterConfigFromChunking -v
```

Expected: 编译失败 — `CleanPageArtifacts` 未定义；函数签名不匹配。

- [ ] **Step 3: 实现清洗纯函数**

创建 `internal/infrastructure/chunker/clean_artifacts.go`：

```go
package chunker

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	artifactLineMaxRunes = 80
	artifactMinRepeats   = 5
	artifactEdgeLines    = 3
)

// pageNumberLine matches conservative full-line page-number patterns. Bare
// numeric lines are deliberately excluded: a line that is only a number is
// often a real list value, and deleting it silently corrupts content.
var pageNumberLine = regexp.MustCompile(
	`^\s*(?:第\s*\d+\s*页(?:\s*[/／]\s*共\s*\d+\s*页)?|Page\s+\d+\s+(?:of|/)\s+\d+|-\s*\d+\s*-)\s*$`)

// CleanPageArtifacts blanks page numbers and repeated short lines (headers,
// footers, watermarks, promo lines) that pollute embeddings and rerank scores.
// The first and last three lines are protected so titles and signatures
// survive. Blanking replaces runes with spaces and keeps newlines, so rune
// offsets into the original text remain valid and source locators built
// before or after the call stay aligned.
func CleanPageArtifacts(text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return text
	}

	type lineSpan struct {
		start, end int
		trimmed    string
	}
	spans := make([]lineSpan, 0, len(runes)/32+1)
	start := 0
	for i, r := range runes {
		if r != '\n' {
			continue
		}
		end := i
		if end > start && runes[end-1] == '\r' {
			end--
		}
		spans = append(spans, lineSpan{start: start, end: end,
			trimmed: strings.TrimSpace(string(runes[start:end]))})
		start = i + 1
	}
	if start < len(runes) {
		spans = append(spans, lineSpan{start: start, end: len(runes),
			trimmed: strings.TrimSpace(string(runes[start:]))})
	}
	if len(spans) <= artifactEdgeLines*2 {
		return text
	}

	counts := make(map[string]int)
	last := len(spans) - artifactEdgeLines
	for i := artifactEdgeLines; i < last; i++ {
		line := spans[i].trimmed
		if line == "" || utf8.RuneCountInString(line) > artifactLineMaxRunes {
			continue
		}
		counts[line]++
	}

	for i := artifactEdgeLines; i < last; i++ {
		line := spans[i].trimmed
		if line == "" {
			continue
		}
		repeated := utf8.RuneCountInString(line) <= artifactLineMaxRunes &&
			counts[line] >= artifactMinRepeats
		if !repeated && !pageNumberLine.MatchString(line) {
			continue
		}
		for j := spans[i].start; j < spans[i].end; j++ {
			runes[j] = ' '
		}
	}
	return string(runes)
}
```

- [ ] **Step 4: 运行清洗测试**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/infrastructure/chunker -run TestCleanPageArtifacts -v
```

Expected: 3 tests PASS。

- [ ] **Step 5: 实现策略默认与调用点接线**

修改 `internal/application/service/knowledge_process.go` 的 `buildSplitterConfigFromChunking`：

```go
func buildSplitterConfigFromChunking(cc types.ChunkingConfig, defaultStrategy string) chunker.SplitterConfig {
	strategy := cc.Strategy
	if strings.TrimSpace(strategy) == "" {
		strategy = defaultStrategy
	}
	return chunker.NormalizeSplitterConfig(chunker.SplitterConfig{
		ChunkSize:    cc.ChunkSize,
		ChunkOverlap: cc.ChunkOverlap,
		Separators:   cc.Separators,
		Strategy:     strategy,
		TokenLimit:   cc.TokenLimit,
		Languages:    cc.Languages,
	})
}
```

在 `knowledge_process.go` 的 `ProcessDocument` 切分点（第 4496 行）改为：

```go
	defaultStrategy := chunker.StrategyAuto
	if s.config != nil && s.config.KnowledgeBase != nil &&
		strings.TrimSpace(s.config.KnowledgeBase.ChunkingStrategy) != "" {
		defaultStrategy = s.config.KnowledgeBase.ChunkingStrategy
	}
	chunkCfg := buildSplitterConfigFromChunking(eff.ChunkingConfig, defaultStrategy)
```

在 `bindStoredImages`（第 4487 行）之后、`buildSourceIndex`（第 4489 行）之前插入清洗：

```go
	if s.config != nil && s.config.KnowledgeBase != nil &&
		s.config.KnowledgeBase.CleanPageArtifacts {
		convertResult.MarkdownContent = chunker.CleanPageArtifacts(convertResult.MarkdownContent)
	}
```

在 `knowledge_create.go` 的第 1450 行改为：

```go
	defaultStrategy := chunker.StrategyAuto
	if s.config != nil && s.config.KnowledgeBase != nil &&
		strings.TrimSpace(s.config.KnowledgeBase.ChunkingStrategy) != "" {
		defaultStrategy = s.config.KnowledgeBase.ChunkingStrategy
	}
	chunkCfg := buildSplitterConfigFromChunking(eff.ChunkingConfig, defaultStrategy)
```

在 `internal/config/config.go` 的 `KnowledgeBaseConfig` 增加：

```go
	ChunkingStrategy   string `yaml:"chunking_strategy" json:"chunking_strategy"`
	CleanPageArtifacts bool   `yaml:"clean_page_artifacts" json:"clean_page_artifacts"`
```

在 `config/config.yaml` 的 `knowledge_base:` 下增加：

```yaml
  chunking_strategy: "auto"
  clean_page_artifacts: true
```

创建 `dataset/ragas/reparse_kb.py`：

```python
#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Trigger reparse for every completed document in the configured KB.

Usage:
  python reparse_kb.py --dry-run   # list targets only
  python reparse_kb.py             # POST /knowledge/{id}/reparse for each
"""

import argparse
import sys
import time

from ragas_eval import BASE, find_kb, list_paged, login


def main():
    parser = argparse.ArgumentParser(description="Reparse the RAGAS knowledge base")
    parser.add_argument("--dry-run", action="store_true")
    parser.add_argument("--timeout", type=int, default=1800)
    args = parser.parse_args()

    s = login()
    kb = find_kb(s)
    knowledge = [k for k in list_paged(
        s, f"{BASE}/knowledge-bases/{kb['id']}/knowledge", {})
        if k.get("parse_status") == "completed"]
    if not knowledge:
        sys.exit("no completed documents found")
    for k in knowledge:
        print(f"target: {k.get('title')} ({k['id']})")
    if args.dry_run:
        return
    for k in knowledge:
        r = s.post(f"{BASE}/knowledge/{k['id']}/reparse", timeout=60)
        r.raise_for_status()
        print(f"reparse requested: {k.get('title')}")

    time.sleep(15)  # let the queue pick the tasks up before polling
    deadline = time.time() + args.timeout
    pending = {k["id"] for k in knowledge}
    while pending and time.time() < deadline:
        current = {k["id"]: k for k in list_paged(
            s, f"{BASE}/knowledge-bases/{kb['id']}/knowledge", {})}
        pending = {kid for kid in pending
                   if (current.get(kid) or {}).get("parse_status")
                   not in ("completed", "failed")}
        print(f"pending: {len(pending)}")
        if pending:
            time.sleep(10)
    if pending:
        sys.exit(f"timeout waiting for: {sorted(pending)}")
    print("all documents reparsed")


if __name__ == "__main__":
    main()
```

- [ ] **Step 6: 运行测试、构建与 dry-run**

```bash
GOTOOLCHAIN=go1.26.0 go test ./internal/infrastructure/chunker -run TestCleanPageArtifacts -v
GOTOOLCHAIN=go1.26.0 go test ./internal/application/service -run TestBuildSplitterConfigFromChunking -v
GOTOOLCHAIN=go1.26.0 go test ./internal/infrastructure/chunker ./internal/application/service
GOTOOLCHAIN=go1.26.0 go build ./...
cd dataset/ragas && python reparse_kb.py --dry-run
```

Expected: 5 tests PASS；构建成功；dry-run 列出「Claude code指南大全」中的 PDF（不发请求）。包内既有 `protected_spans_test.go` / `fenced_code_test.go` 回归也必须全绿，确保清洗后的表格与代码块不被劈开。

- [ ] **Step 7: 提交**

```bash
git add internal/infrastructure/chunker/clean_artifacts.go internal/infrastructure/chunker/clean_artifacts_test.go internal/application/service/chunking_config_test.go internal/application/service/knowledge_process.go internal/application/service/knowledge_create.go internal/config/config.go config/config.yaml dataset/ragas/reparse_kb.py
git commit -m "feat(chunking): default to auto strategy and clean page artifacts"
```

---

## Task 11: 全量验证与 P0/P1 验收轮次

**Files:**
- 无代码改动；产出评测归档：
  - `dataset/ragas/results-p0.jsonl`、`dataset/ragas/ragas_report-p0.csv`、`dataset/ragas/ragas_report-p0.md`、`dataset/ragas/probe_results-p0.jsonl`
  - `dataset/ragas/results-p1.jsonl`、`dataset/ragas/ragas_report-p1.csv`、`dataset/ragas/ragas_report-p1.md`、`dataset/ragas/probe_results-p1.jsonl`

**Interfaces:**
- Consumes: Tasks 1-10 全部产物；本机运行中的后端。

- [ ] **Step 1: 全量 Go 测试（无 -race）**

```bash
GOTOOLCHAIN=go1.26.0 go test ./...
```

Expected: 全绿。若失败，先修复再进入评测；不得带失败测试进入验收。

- [ ] **Step 2: 重启后端并确认配置生效**

按本机现有方式重启 WeKnora 后端（若是 `go run` 开发模式：停止进程后执行 `GOTOOLCHAIN=go1.26.0 go run ./cmd/server`；若是 docker compose：`docker compose restart`）。启动日志应包含新插件注册无错误。确认 `config/config.yaml` 中 `context_max_chars: 24000`、`enable_query_decomposition: true` 已加载。

- [ ] **Step 3: P0 轮次（不重建索引）**

```bash
cd dataset/ragas
python ragas_eval.py ask --tag p0
python ragas_eval.py score --tag p0
python make_report.py --current ragas_report-p0.csv --baseline ragas_report-baseline.csv --out ragas_report-p0.md
python run_probes.py --tag p0 || true
```

Expected:
- `ragas_report-p0.csv` 生成；`ragas_report-p0.md` 含「与基线对比」表。
- `probe_results-p0.jsonl` 生成。
- 打开 SSE 日志/响应抽查：仍只有既有事件类型，无新事件、无 `<ref>` 泄漏。

- [ ] **Step 4: 对照 P0 门槛**

| 指标 | 门槛 |
|---|---|
| answer_correctness | ≥0.56 且有效样本 ≥7/9 |
| context_precision | ≥0.68 |
| answer_relevancy | ≥0.72 |
| faithfulness | ≥0.84 |
| context_recall | ≥0.80 |
| 指标覆盖率 | ≥40/45 |
| 探针 | 5/5 通过（P1/P2/P5 的 MANUAL 需人工确认答案合理） |

全部达标 → 进入 Step 5。任一未达标 → 按单机制归因：先关 `enable_query_decomposition` 重跑 `ask/score --tag p0-nodecomp`；再设 `context_max_chars: -1` 重跑 `--tag p0-nobudget`；再 `context_max_per_document: 10000` 重跑；最后回滚提示词文件。把对比表写入 `ragas_report-p0.md` 后决定保留/回滚单项，不得整批盲回滚。

- [ ] **Step 5: P1 重建索引**

```bash
cd dataset/ragas
python reparse_kb.py
```

Expected: 所有文档 reparse 完成。检查后端日志出现 `Split document into N chunks`；N 与旧值（2,722）不同属正常。通过 UI/预览接口抽查 10 个块：标题层级完整、表格/代码块未被劈开、页眉页脚消失。

- [ ] **Step 6: P1 轮次**

```bash
cd dataset/ragas
python ragas_eval.py ask --tag p1
python ragas_eval.py score --tag p1
python make_report.py --current ragas_report-p1.csv --baseline ragas_report-p0.csv --out ragas_report-p1.md
python run_probes.py --tag p1 || true
```

Expected: P0/P1 门槛全部满足；context_recall 不低于 0.80；探针 3（精确值 `bcefghj`）通过。

- [ ] **Step 7: 可选 rerank 实验与预算扫描**

```bash
cd dataset/ragas
# 若已按 docs/rerank-integration.md 配置模型：
python ragas_eval.py ask --tag p1-rerank
python ragas_eval.py score --tag p1-rerank
# 预算校准（仅在 precision 未达标时）：
python budget_scan.py --budget 32000 --source results-p1.jsonl
python ragas_eval.py score --tag budget32000
```

Expected: 有模型时 `ragas_report-p1-rerank.csv` 的 context_precision 不低于 P1；无模型时跳过，不影响验收。

- [ ] **Step 8: 归档与结论**

把基线、P0、P1 的 CSV/Markdown/探针结果保留在 `dataset/ragas/`，在 P1 报告末尾写一段结论，逐项对应规格第 3 节的三项要求（问题定位、pipeshub 对标、改动点/理由/预期效果）。回滚方案写入结论：

```text
切分回滚：chunking_strategy: legacy + python reparse_kb.py
子查询回滚：enable_query_decomposition: false
预算关闭：context_max_chars: -1
按文档限额关闭：context_max_per_document: 10000
rerank 关闭：enable_rerank: false
提示词回滚：git revert 对应 config/prompt_templates 提交
```

- [ ] **Step 9: 提交评测归档**

```bash
git add dataset/ragas/results-p0.jsonl dataset/ragas/ragas_report-p0.csv dataset/ragas/ragas_report-p0.md dataset/ragas/probe_results-p0.jsonl dataset/ragas/results-p1.jsonl dataset/ragas/ragas_report-p1.csv dataset/ragas/ragas_report-p1.md dataset/ragas/probe_results-p1.jsonl
git commit -m "docs(eval): record P0/P1 RAGAS rounds and regression probes"
```
