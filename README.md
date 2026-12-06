<p align="center">
  <b>WeKnora 二次开发版</b><br/>
  <sub>面向「知识密集型、多项目并行团队」的知识问答 Agent Harness</sub>
</p>

<p align="center">
  <a href="https://gitee.com/zuo-changjian/new-we-knora"><img alt="Gitee" src="https://img.shields.io/badge/Gitee-new--we--knora-c71d23?style=flat-square&labelColor=101f38"></a>
  <a href="https://github.com/Tencent/WeKnora"><img alt="Upstream" src="https://img.shields.io/badge/upstream-Tencent%2FWeKnora%20v0.9.1-b8863b?style=flat-square&labelColor=101f38"></a>
  <a href="./LICENSE"><img alt="License" src="https://img.shields.io/badge/license-MIT-b8863b?style=flat-square&labelColor=101f38"></a>
  <img alt="Commits" src="https://img.shields.io/badge/fork%20commits-131-b8863b?style=flat-square&labelColor=101f38">
</p>

<p align="center">
  <a href="#项目介绍">项目介绍</a> ·
  <a href="#二次开发总览">二次开发总览</a> ·
  <a href="#新增功能">新增功能</a> ·
  <a href="#rag-质量评测与优化">RAG 评测</a> ·
  <a href="#开发方法与协作">开发方法</a> ·
  <a href="#快速开始">快速开始</a> ·
  <a href="#与原项目的关系">与原项目的关系</a>
</p>

---

## 项目介绍

本仓库是腾讯开源项目 [WeKnora](https://github.com/Tencent/WeKnora)（v0.9.1）的**二次开发版本**，Gitee 地址：[zuo-changjian/new-we-knora](https://gitee.com/zuo-changjian/new-we-knora)。

WeKnora 本身是一个基于 LLM 的企业级知识管理框架：文档解析 → 分块 → 向量化 → 混合检索 → RAG 问答 / Agent 推理 / 自动 Wiki，具备多工作空间 RBAC、多模型供应商、多向量库、IM 渠道与 MCP 等完整能力。这些**原有能力保持不变**，使用方式与官方文档一致（见文末「快速开始」）。

在此基础上，本分支围绕赛题《为知识密集型、多项目并行团队构建知识问答 Agent Harness》，做了两方面工作：

1. **功能扩展**：文档生命周期管理、通用知识库、文档质量治理、隐性经验提取，以及项目作用域隔离、深检索模式、上传人标识等增强；
2. **RAG 质量优化**：用 [RAGAS](https://github.com/explodinggradients/ragas) 建立可量化基线，重构检索选择层，在**没有 rerank 模型**的部署下把上下文精确率从 0.619 提升到 0.910。

## 二次开发总览

| 方向 | 能力 | 解决的用户痛点 |
|------|------|----------------|
| 知识时效 | **文档生命周期管理**（五态 + 有效期 + 检索过滤） | 旧策略、被取代结论被当成现行知识召回 |
| 多项目复用 | **通用知识库**（文件/文件夹上传 → 绑定多个知识库） | 一份文件被多个项目使用，重复上传、跨项目「串戏」 |
| 文档质量 | **文档质量治理**（确定性规则 + 质量报告 + advisory/enforce 门禁） | 文档结构缺失、元数据不全、内部锚点失效却无人发现 |
| 隐性经验 | **隐性经验提取**（上传后 AI 追问 → 生成「情境判断知识」） | 老员工的经验随人走，文档里只有显性信息 |
| 作用域隔离 | **项目实体 + 检索强制作用域过滤 + 审计** | 多项目并行时误召回其它项目的知识库 |
| 检索深度 | **Deep Retrieval 模式**（预算控制、短缺重查、饱和停止、grounding 门禁） | 多跳/对比类问题单轮检索失败 |
| 协作归属 | **文件级上传人标识 + 共享空间通用文档联动** | 共享空间里不知道文档是谁上传的 |
| 回答质量 | **RAG 检索层重构**（三级降级 + MMR + 肘部截断 + 全链路诊断） | 无 rerank 模型时上下文精确率低、改进无法归因 |

## 新增功能

### 1. 文档生命周期管理

WeKnora 的文档只有解析状态，没有「时效」概念——一份已过期的旧规范和当前生效的规范会以相同权重被召回。本功能给每份文档增加**五态生命周期**与**有效期**：

| 状态 | 含义 | 默认参与检索 |
|------|------|:---:|
| `active` 当前生效 | 正在使用的知识 | ✅ |
| `pending` 待确认变化 | 有变更待确认 | ❌ |
| `historical` 历史结论 | 保留作参考 | ❌ |
| `expired` 已过期 | 已失效 | ❌ |
| `superseded` 被取代 | 被新文档替代 | ❌ |

- 检索**默认只召回「当前生效」**的文档；调用方可通过 `IncludeLifecycleStates` 显式把历史/过期/待确认等状态加入召回范围。
- 支持 `valid_from` / `valid_to` 有效期；`active` 且已过 `valid_to` 的文档在**读时虚拟判为 `expired`**，不改写库中数据。
- 列表支持按状态筛选，编辑弹窗可设置状态与备注。

<p align="center"><img src="./docs/images/fork/lifecycle-setting.png" alt="文档生命周期设置" width="100%"></p>
<p align="center"><sub>文档生命周期设置：五态选择 + 有效期 + 备注</sub></p>

<p align="center"><img src="./docs/images/fork/lifecycle-filter.png" alt="按生命周期状态筛选文档" width="100%"></p>
<p align="center"><sub>列表按生命周期状态筛选，单独处理某一类文档</sub></p>

### 2. 通用知识库

一个文件可能被多个项目共用，而原生知识库中一个文档只能属于一个 KB。本功能在知识库列表新增「**通用**」分区：

- 可上传**单个文件**或**整个文件夹**，上传后勾选要生效的目标知识库；
- AI 检索某个知识库时，会**一并检索绑定到它的通用文件/文件夹**；
- 文件夹按路径前缀动态解析成员——新增文件自动纳入，删除/移动自动反映，无需维护成员表；
- 实现上复用现有上传、解析、分块、向量化与检索链路，只在 service 层注入 `knowledge_ids`，检索器零改动；
- 共享空间下，通用批次与共享 KB 双向可见，并记录**每个文件的上传人**。

<p align="center"><img src="./docs/images/fork/universal-upload.png" alt="上传通用文件并选择生效的知识库" width="100%"></p>
<p align="center"><sub>上传文件/文件夹后勾选生效的知识库</sub></p>

<p align="center"><img src="./docs/images/fork/universal-section.png" alt="知识库中的通用分区" width="100%"></p>
<p align="center"><sub>知识库列表中的「通用」分区及上传人信息</sub></p>

### 3. 文档质量治理

针对文档质量差、结构缺失的问题，新增**不依赖 LLM 的确定性规则**治理能力，分两个阶段：

1. **入库时抓快照**（`processChunks`，此时全文还在手上）：用 goldmark 解析文档结构并落库，记录标题层级、空章节、链接、代码块、TODO 占位、frontmatter；
2. **异步执行规则**（`knowledge:quality` 任务）：按 Diátaxis 四类模板（教程 / 操作指南 / 技术参考 / 概念解释）评估，写入 `quality_status`。

检查项包括：标题跳级、空章节、未闭合代码块、占位文本、缺必需章节、缺元数据、坏锚点。文件管理菜单可直接进入质量报告。

治理模式有两种：

- **advisory（默认）**：只出报告，不合格文档照常被检索；
- **enforce**：不合格文档在检索时被过滤掉（仍在列表可见、可查看报告）。

<p align="center"><img src="./docs/images/fork/quality-entry.png" alt="生命周期设置与质量报告入口" width="100%"></p>
<p align="center"><sub>文件管理菜单中的「生命周期设置」与「质量报告」入口</sub></p>

<p align="center"><img src="./docs/images/fork/quality-overview.png" alt="知识库质量概览与门禁开关" width="100%"></p>
<p align="center"><sub>知识库质量概览：通过率、状态分布、高频问题、advisory / enforce 开关</sub></p>

<p align="center"><img src="./docs/images/fork/quality-report.png" alt="文档质量报告" width="100%"></p>
<p align="center"><sub>质量报告：逐条不合格原因与检查项明细（含行号定位）</sub></p>

### 4. 隐性经验提取（情境判断知识）

有些隐性经验很难直接写进文档：为什么这么配、什么情况下不要用、出问题先查哪里。本功能在文件上传并解析完成后，由 AI 基于文档内容向员工**反向提问**，把隐性经验问出来：

1. 上传完成后弹窗询问「是否加入情境判断知识文件？」；
2. 点「是」后，AI 用对话模型生成第 1 个高价值问题；用户回答后再决定下一问，**最多 5 问**，信息足够即止（上限由服务端强制，前端无法绕过）；
3. 提取完成后生成一份 Markdown 知识条目，命名 `原文件名 + 情境判断知识`，并入**同一知识库、同一目录**，立即可检索；
4. 会话与问答独立落表，刷新或重进可恢复；生成走原子化提交，失败可回滚。

<p align="center"><img src="./docs/images/fork/situational-prompt.png" alt="上传后提示是否进入隐性经验提取" width="100%"></p>
<p align="center"><sub>上传解析完成后提示是否提取隐性经验</sub></p>

<p align="center"><img src="./docs/images/fork/situational-qa.png" alt="AI 逐条追问提取细节" width="100%"></p>
<p align="center"><sub>AI 针对文件内容逐条提问、提取细节</sub></p>

<p align="center"><img src="./docs/images/fork/situational-generated.png" alt="提取结果生成文档并加入知识库" width="100%"></p>
<p align="center"><sub>提取完成，生成的知识条目已加入当前知识库</sub></p>

<p align="center"><img src="./docs/images/fork/situational-doc.png" alt="生成的隐性经验文档" width="100%"></p>
<p align="center"><sub>生成的「情境判断知识」文档：情境背景 / 关键判断 / 操作要点 / 隐性经验</sub></p>

### 5. 其他增强

- **项目实体与作用域隔离**：新增 `Project` 一等实体，知识库与会话可绑定项目；在项目上下文中检索只召回「该项目 KB ∪ 通用 KB」，越界 KB 即使被误传也会被服务端丢弃并记审计。
- **Deep Retrieval 模式**：在 Agent 链路新增可显式选择的深检索档，具备独立检索轮次/调用/墙钟预算、零结果与低分定向重查、连续无新增证据的饱和停止，以及答案放行前的 grounding 硬门禁。
- **答案正确性 P0 优化**：查询改写输出子查询并并行扇出 + RRF 融合、按文档配额限流、24K 字符上下文预算、强化 grounding/引用/冲突优先级提示词、默认 auto 切块并清洗页眉页脚等页面痕迹。
- **上传人标识**：文档记录文件级上传人，列表展示；共享空间内通用文档与共享 KB 双向联动。

## RAG 质量评测与优化

### 评测方法

用开源框架 **RAGAS** 对二次开发前后的回答质量做同口径对比。知识库为单篇 PDF「Claude code 指南大全」（2,722 个分块，约 82 万字），对话模型 `deepseek-flash`，向量模型 `Embedding-3`（2048 维），**部署中未配置 rerank 模型**。

评测流程：RAGAS 自动生成 9 道测试题（含标准答案）→ 逐题调用 `POST /knowledge-chat` 采集答案与检索上下文 → RAGAS 五项指标打分。

<p align="center"><img src="./docs/images/fork/ragas-repo.png" alt="ragas 评测框架" width="100%"></p>
<p align="center"><sub>RAGAS：评估 RAG 系统的开源框架</sub></p>

### 基线结果

<p align="center"><img src="./docs/images/fork/ragas-baseline.png" alt="WeKnora 原项目基线评测" width="100%"></p>
<p align="center"><sub>基线：faithfulness 0.864 / answer_relevancy 0.694 / context_precision 0.619 / context_recall 0.819 / answer_correctness 0.468</sub></p>

### 优化后结果

<p align="center"><img src="./docs/images/fork/ragas-optimized.png" alt="优化后评测结果" width="100%"></p>
<p align="center"><sub>优化后：context_precision 提升最明显（0.619 → 0.910）</sub></p>

| 指标 | 基线 | 优化后 | 变化 |
|------|-----:|------:|:----:|
| faithfulness 忠实度 | 0.864 | **0.924** | +0.060 |
| answer_relevancy 答案相关性 | 0.694 | **0.707** | +0.013 |
| context_precision 上下文精确率 | 0.619 | **0.910** | **+0.291** |
| context_recall 上下文召回率 | 0.819 | **0.838** | +0.019 |
| answer_correctness 答案正确性 | 0.468 | 0.445 | −0.023 |

### 上下文精确率优化：重构检索选择层

提升思路是把原本分散、脆弱、只认单一模型的 rerank，重构成「**统一入口 + 三级降级 + 多信号自适应截断 + MMR 去冗余 + 全链路可归因**」的检索选择层。核心思想是——即使没有任何 rerank 模型，也能靠确定性算法把检索质量（尤其是 precision）显著抬高。

```
CHUNK_SEARCH_PARALLEL
  → CHUNK_RERANK（始终执行，不再静默跳过）
      ├─ cross_encoder   有 rerank 模型：现有打分链
      ├─ llm_fallback    无模型：chat 模型一次 listwise 打分
      └─ score_fallback  都不可用：向量分/RRF 相对分位
      → 阈值 → AlwaysKeepTop → 肘部截断（min 4 / max 30）→ MMR（λ=0.7）
  → CHUNK_MERGE（邻块扩展只作用于排名前 10）
  → FILTER_TOP_K（文档配额 + 硬上限）
  → CONTEXT_BUDGET（24K 字符兜底）
```

- **三级降级**：模型缺失、加载失败、调用失败都不会再「直接返回检索序」，而是逐级降级，绝不返回空结果；
- **确定性代理分**：无模型时用向量相似度或归一化 RRF 分作为相关性信号，配合相对分位阈值剔除长尾；
- **肘部截断 + MMR**：按分数分布自适应决定保留条数，再以 MMR 去除冗余，输出按最终分数降序；
- **全链路诊断**：每次选择记录 `selection_mode`、肘部保留数、丢弃数，支持 rerank / top-k / MMR 消融与回归定位。

> **关于 answer_correctness 略降**：分析后归因于 RAGAS 的评测口径——标准答案是从单个文本块机械切出的残缺片段，而 WeKnora 的回答由 6–8 个块综合而成；用 F1/precision 拿「残缺标准答案」对比「完整答案」，答案越完整、多出的正确信息越多反而越被扣分。这一项未做针对性优化，已列为后续方向（重新设计评测方式）。

## 开发方法与协作

**开发工具**：全程使用 **Claude Code**——通过 magpie 把其它 Agent 的积分接入 Claude Code 使用，另外配合 DeepSeek 官方的按量付费 API。

<p align="center">
  <img src="./docs/images/fork/cost-deepseek.png" alt="DeepSeek API 用量与费用" width="48%">
  <img src="./docs/images/fork/cost-claude.png" alt="Claude Code 调用量统计" width="48%">
</p>
<p align="center"><sub>左：DeepSeek 官方 API 的用量与费用记录；右：Claude Code 的调用量统计（magpie 用量面板）</sub></p>

**需求调研**：先让 Claude Code 在 GitHub 上检索、筛选符合赛题、适合二次开发的项目，并对比 WeKnora / Dify / RAGFlow 等候选；再用 Claude Code 做了一次六大平台的用户痛点调研，据此界定开发范围。

<p align="center">
  <img src="./docs/images/fork/project-search.png" alt="用 Claude Code 检索并筛选候选项目" width="48%">
  <img src="./docs/images/fork/project-compare.png" alt="候选项目对比" width="48%">
</p>
<p align="center"><sub>左：用 Claude Code 检索并筛选候选项目；右：WeKnora 与 Dify、RAGFlow 等候选对比</sub></p>

<p align="center"><img src="./docs/images/fork/painpoint-research.png" alt="六大平台用户痛点调研" width="72%"></p>
<p align="center"><sub>六大平台用户痛点调研报告</sub></p>

**代码评审**：原计划由一个主 Agent 派生多个子 Agent 并行 code-review，实测发现子 Agent 无法二次派生、也无法中途提问，两个视角相互隔离的价值会丢失；最终改为**同时开两个 Claude Code 窗口**，分别对同一份设计对应的实现做 review，再由人工挑选 P0/P1 真问题交给 Claude Code 修复。

<p align="center"><img src="./docs/images/fork/dual-code-review.png" alt="双 Claude Code 窗口并行 code-review" width="100%"></p>
<p align="center"><sub>双 Claude Code 窗口并行执行 code-review</sub></p>

**工程约束**：所有设计先落 `docs/superpowers/specs/`，再出实现计划、按提交粒度推进；新增能力全部走双库迁移（Postgres + SQLite），并配套单元测试与端到端验证。

## 快速开始

与原项目一致，依赖 Docker / Docker Compose / Git：

```bash
git clone https://gitee.com/zuo-changjian/new-we-knora.git
cd new-we-knora
cp .env.example .env    # 按注释填写模型与存储配置
docker compose pull
docker compose up -d
```

| 服务 | 地址 |
|------|------|
| Web UI | `http://localhost` |
| 后端 API | `http://localhost:8080` |
| Langfuse 追踪（可选） | `http://localhost:3000` |

频繁改代码时用开发模式，无需重建镜像：

```bash
make dev-start      # 启动基础设施
make dev-app        # 启动后端（新终端）
make dev-frontend   # 启动前端（新终端）
```

部署拓扑、可选 profile（neo4j / minio / langfuse）、Lite 单机版、Kubernetes（Helm）等请参考官方文档：[安装](https://weknora.weixin.qq.com/docs/01-getting-started/02-installation) · [配置](https://weknora.weixin.qq.com/docs/01-getting-started/04-configuration) · [开发指南](https://weknora.weixin.qq.com/docs/06-development/01-dev-guide)。

## 二次开发涉及的模块

```
internal/
├── quality/                       # 文档质量：outline 解析 / Diátaxis 规则 / 评估
├── reranking/                     # 检索选择层：select.go / llm_reranker.go / mmr.go
├── application/service/
│   ├── knowledge_lifecycle.go     # 生命周期状态与有效期
│   ├── knowledge_quality.go       # 质量快照、异步评估、门禁、聚合
│   ├── universal_document.go      # 通用库、上传批次、绑定与检索注入
│   ├── situational_knowledge.go   # 隐性经验提取会话
│   ├── project.go                 # 项目实体与作用域
│   └── project_scope_enforce.go   # 检索强制作用域过滤 + 审计
├── handler/                       # 对应 HTTP 接口
└── migrations/                    # 双库迁移（Postgres / SQLite）
frontend/src/views/knowledge/components/
├── QualityReportDrawer.vue        # 文档质量报告
├── QualityOverviewDrawer.vue      # KB 质量治理面板
├── UniversalDocPanel.vue          # 通用文档分区
├── UniversalDocBindDialog.vue     # 生效知识库绑定
├── SituationalPromptDialog.vue    # 隐性经验提取入口
└── SituationalKnowledgeDialog.vue # 会话式追问
dataset/ragas/                     # RAGAS 评测脚本、数据集与前后对比报告
docs/superpowers/specs/            # 每项能力的设计文档
docs/superpowers/plans/            # 实现计划
```

## 与原项目的关系

- **上游**：[Tencent/WeKnora](https://github.com/Tencent/WeKnora) v0.9.1，本仓库在其上二次开发，原有功能、API 与部署方式保持兼容。
- **本仓库**：[gitee.com/zuo-changjian/new-we-knora](https://gitee.com/zuo-changjian/new-we-knora)。
- **许可**：沿用上游 [MIT License](./LICENSE)；第三方组件声明见 [THIRD_PARTY_NOTICES.md](./THIRD_PARTY_NOTICES.md)。
- **上游文档**：完整产品文档在 [weknora.weixin.qq.com/docs](https://weknora.weixin.qq.com/docs/)，本 README 只覆盖二次开发部分。

## 许可

[MIT](./LICENSE) © Tencent WeKnora contributors；二次开发部分同样以 MIT 许可发布。
