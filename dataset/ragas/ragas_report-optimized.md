# WeKnora × RAGAS 评测报告

- **日期**：2026-12-04
- **被测系统**：WeKnora（`D:\code\Bytedance\Newbusinessgame\WeKnora`，localhost:8080）
- **模型配置**：对话 `deepseek-flash`（api.deepseek.com）+ 向量 `Embedding-3`（智谱，2048 维）
- **知识库**：「Claude code指南大全」— 1 篇 PDF，2,722 个文本分块，约 82 万字，解析 completed
- **评测工具**：RAGAS 0.4.4，裁判 `deepseek-flash`，向量 `embedding-3`

## 测试方法

```
① gen   RAGAS TestsetGenerator 从 PDF 分块均匀抽样 → 自动生成 9 道测试题（含标准答案）
② ask   逐题调用 POST /knowledge-chat → 采集答案 + references 检索上下文
③ score RAGAS 五项指标打分
```

## 测试配置说明

测试准备阶段发现并处理了以下与配置相关的问题（当前均已生效）：

1. **WeKnora 输出预算**：`config/config.yaml` 的 `conversation.summary.max_completion_tokens` 已由 1024 调整为 **16384**。`deepseek-flash` 是推理模型，较小的输出预算会被思考过程耗尽，导致正文无法产出。调整后 9/9 题均产出完整答案。
2. **RAGAS 打分参数**：`RunConfig(timeout=600, max_retries=3, max_workers=8)`，避免推理模型响应慢导致的评测超时。
3. **DeepSeek 采样限制**：`AnswerRelevancy(strictness=1)`，DeepSeek 不支持 n>1 采样。

## 评测结果

| 指标 | 含义 | 得分 | 有效样本 |
|------|------|------|---------|
| faithfulness 忠实度 | 答案是否以检索内容为依据（防幻觉） | **0.924** | 9/9 |
| answer_relevancy 答案相关性 | 答案是否切题 | **0.707** | 9/9 |
| context_precision 上下文精确率 | 检索块中有效内容的比例/排序 | **0.910** | 9/9 |
| context_recall 上下文召回率 | 标准答案所需信息是否被检索到 | **0.838** | 9/9 |
| answer_correctness 答案正确性 | 与标准答案的事实一致度 | **0.445** | 9/9 |

## 逐题明细

| 题 | 问题（截断） | 答案字数 | 检索块 | faithful | relevancy | ctx_precision | ctx_recall | correctness |
|----|-------------|---------|--------|----------|-----------|---------------|------------|-------------|
| 1 | As an AI programming tools engineer responsible for evaluati… | 344 | 4 | 1.000 | 0.739 | 1.000 | 1.000 | 0.635 |
| 2 | Claude Code permission modes Default acceptEdits Plan Auto c… | 722 | 3 | 0.956 | 0.588 | 0.833 | 1.000 | 0.463 |
| 3 | Claude Code Tool 接口设计中的 Zod 校验与输入输出 Schema 在 GitHub 指南里有哪些要点… | 604 | 6 | 1.000 | 0.600 | 1.000 | 1.000 | 0.355 |
| 4 | 这个 Claude Code 完全指南里，小红书 ID 是哪个哦？ | 162 | 7 | 0.667 | 0.550 | 1.000 | 1.000 | 0.523 |
| 5 | 我是负责评估 Claude Code 架构、权限模型和工程工作流的林澈，想请教一个比较长的问题：在 Lab 1 最简 A… | 770 | 8 | 0.972 | 0.661 | 1.000 | 1.000 | 0.272 |
| 6 | 为什么 Claude Code 在 TypeScript 之外使用 Zod 校验工具 Schema？ | 418 | 6 | 0.875 | 0.785 | 1.000 | 1.000 | 0.371 |
| 7 | How does Claude Code’s TypeScript-based Tool interface use Z… | 966 | 4 | 0.900 | 0.825 | 0.917 | 0.667 | 0.355 |
| 8 | Claude Code 完全指南 V2 在线版交互 Mermaid 图表如何帮助理解 Claude Code 的权限模式… | 627 | 7 | 0.943 | 0.667 | 0.583 | 0.375 | 0.515 |
| 9 | Mermaid 图哪里看？六模式里 Plan 能改代码吗？ | 262 | 6 | 1.000 | 0.946 | 0.854 | 0.500 | 0.515 |

“—”表示该题该指标未产出（DeepSeek 400/超时）。

## 与基线对比

基线文件：`ragas_report.csv`。

| 指标 | 基线均值 | 本轮均值 | Δ | 基线有效 | 本轮有效 |
|------|---------|---------|----|---------|---------|
| faithfulness 忠实度 | 0.864 | 0.924 | 0.059 | 7/9 | 9/9 |
| answer_relevancy 答案相关性 | 0.694 | 0.707 | 0.013 | 5/9 | 9/9 |
| context_precision 上下文精确率 | 0.619 | 0.910 | 0.291 | 7/9 | 9/9 |
| context_recall 上下文召回率 | 0.819 | 0.838 | 0.019 | 9/9 | 9/9 |
| answer_correctness 答案正确性 | 0.468 | 0.445 | -0.023 | 4/9 | 9/9 |

### 逐题 answer_correctness 对比

| 题 | 问题（截断） | 基线 | 本轮 | Δ |
|----|-------------|------|------|---|
| 1 | As an AI programming tools engineer responsible for evaluati… | 0.468 | 0.635 | 0.167 |
| 2 | Claude Code permission modes Default acceptEdits Plan Auto c… | — | 0.463 | — |
| 3 | Claude Code Tool 接口设计中的 Zod 校验与输入输出 Schema 在 GitHub 指南里有哪些要点… | — | 0.355 | — |
| 4 | 这个 Claude Code 完全指南里，小红书 ID 是哪个哦？ | 0.423 | 0.523 | 0.099 |
| 5 | 我是负责评估 Claude Code 架构、权限模型和工程工作流的林澈，想请教一个比较长的问题：在 Lab 1 最简 A… | — | 0.272 | — |
| 6 | 为什么 Claude Code 在 TypeScript 之外使用 Zod 校验工具 Schema？ | 0.602 | 0.371 | -0.232 |
| 7 | How does Claude Code’s TypeScript-based Tool interface use Z… | — | 0.355 | — |
| 8 | Claude Code 完全指南 V2 在线版交互 Mermaid 图表如何帮助理解 Claude Code 的权限模式… | — | 0.515 | — |
| 9 | Mermaid 图哪里看？六模式里 Plan 能改代码吗？ | 0.377 | 0.515 | 0.137 |

## 优化前后对比（同题、均全有效，可直接比）

基线 `ragas_report.csv` 只有 4/9 题的 answer_correctness 有效，均分来自偏易的子集，不能直接比。下表用优化前同一批题、同样全有效的 `ragas_report-rerun.csv` 做 apples-to-apples 对照。

| 指标 | 优化前 | 优化后 | Δ |
|------|--------|--------|---|
| faithfulness 忠实度 | 0.914 | 0.924 | 0.009 |
| answer_relevancy 答案相关性 | 0.735 | 0.707 | -0.028 |
| context_precision 上下文精确率 | 0.823 | 0.910 | 0.086 |
| context_recall 上下文召回率 | 0.782 | 0.838 | 0.056 |
| answer_correctness 答案正确性 | 0.395 | 0.445 | 0.050 |

平均答案长度：1374 → 542 字（-61%）。

### 逐题 answer_correctness（优化前 → 优化后）

| 题 | 问题（截断） | 优化前 | 优化后 | Δ | 答案长度 前→后 |
|----|-------------|--------|--------|---|----------------|
| 1 | As an AI programming tools engineer responsible for evaluati… | 0.621 | 0.635 | 0.014 | 143 → 344 |
| 2 | Claude Code permission modes Default acceptEdits Plan Auto c… | 0.430 | 0.463 | 0.033 | 2045 → 722 |
| 3 | Claude Code Tool 接口设计中的 Zod 校验与输入输出 Schema 在 GitHub 指南里有哪些要点… | 0.241 | 0.355 | 0.114 | 2102 → 604 |
| 4 | 这个 Claude Code 完全指南里，小红书 ID 是哪个哦？ | 0.527 | 0.523 | -0.004 | 166 → 162 |
| 5 | 我是负责评估 Claude Code 架构、权限模型和工程工作流的林澈，想请教一个比较长的问题：在 Lab 1 最简 A… | 0.417 | 0.272 | -0.145 | 2070 → 770 |
| 6 | 为什么 Claude Code 在 TypeScript 之外使用 Zod 校验工具 Schema？ | 0.309 | 0.371 | 0.061 | 842 → 418 |
| 7 | How does Claude Code’s TypeScript-based Tool interface use Z… | 0.304 | 0.355 | 0.051 | 1888 → 966 |
| 8 | Claude Code 完全指南 V2 在线版交互 Mermaid 图表如何帮助理解 Claude Code 的权限模式… | 0.394 | 0.515 | 0.120 | 2338 → 627 |
| 9 | Mermaid 图哪里看？六模式里 Plan 能改代码吗？ | 0.309 | 0.515 | 0.206 | 774 → 262 |

## 结论（基线快照）

> 以下要点按本轮 CSV 动态计算；有效样本即非 NaN 的题数，答案正确性有效样本 9/9。

1. **检索召回**：context_recall 均值 0.838，共 6/9 题召回 1.0。
2. **忠实度**：faithfulness 均值 0.924。
3. **答案正确性**：均值 0.445；有效 9/9 题，其中 <0.5 的有 5 题。
4. **检索未命中**：检索块为 0 的题共 0 道。
5. **上下文精确率**：均值 0.910；有检索结果的题 3–8 块，建议视排名调 rerank 或收紧阈值。

## 数据完整性

9×5=45 个指标项中 45 项成功、缺失 0 项（NaN）。

## 复跑方式

```powershell
cd D:\code\Bytedance\Newbusinessgame\WeKnora\dataset\ragas
$env:WEKNORA_EMAIL = "<email>"
$env:WEKNORA_PASSWORD = "<密码>"
$env:ZHIPU_API_KEY = "<智谱key>"
$env:DEEPSEEK_API_KEY = "<DeepSeek key>"
python ragas_eval.py gen     # 重新出题（可选）
python ragas_eval.py ask     # 重新采集
python ragas_eval.py score   # 打分
python make_report.py        # 重新生成本报告
```

## 产物文件

| 文件 | 内容 |
|------|------|
| `testset.jsonl` | 9 道测试题（问题 + 标准答案 + 出题依据） |
| `results-optimized.jsonl` | 每题 WeKnora 答案 + 检索上下文 |
| `ragas_report-optimized.csv` | 每题五项指标明细 |
| `ragas_eval.py` | 评测脚本（gen / ask / score / all） |
| `make_report.py` | 本报告生成脚本 |
