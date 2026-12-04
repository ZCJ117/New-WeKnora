# Rerank 接入（可选）

WeKnora 的 rerank stage 现在始终执行相关性选择：

- 配置了 cross-encoder → `selection_mode=cross_encoder`
- 无 cross-encoder、`conversation.rerank_llm_fallback=true` 且有对话模型 → `selection_mode=llm_fallback`
- 都没有 → `selection_mode=score_fallback`（`VectorScore` / RRF 相对分位，仍做肘部与 MMR）

`enable_rerank=false` 仍是总开关；关闭时诊断 `outcome=disabled`，结果保持不变。

## 本地 cross-encoder

1. 安装依赖：`pip install fastapi uvicorn torch transformers`。
2. 启动服务：

   ```bash
   RERANK_MODEL_PATH=/path/to/rerank_model python rerank_server_demo.py
   ```

   可选环境变量：`RERANK_DEVICE`（`auto`/`cpu`/`cuda`）、`RERANK_BATCH_SIZE`（16）、`RERANK_MAX_LENGTH`（512）、`RERANK_MAX_DOCUMENTS`（200）、`RERANK_MAX_DOCUMENT_CHARS`（8000）、`RERANK_PORT`（8000）、`RERANK_HOST`。
   `RERANK_MODEL_PATH` 可以是本地模型目录，也可以是 Hugging Face Hub ID。
   模型选择：GPU 用默认 `BAAI/bge-reranker-v2-m3`；CPU 可换 `BAAI/bge-reranker-base`，并在 `RERANK_MODEL_PATH` 指过去。
   默认值 `BAAI/bge-reranker-v2-m3` 首次启动时需联网下载（或已预下载/缓存中可用），离线环境请改用本地目录。
3. 健康检查：`curl http://127.0.0.1:8000/health`。
4. 在模型管理或租户 RetrievalConfig 中创建 rerank 模型：
   - Provider: `generic`
   - Base URL: `http://127.0.0.1:8000`
   - Model 名称任意，与演示服务约定一致即可。
5. 在 `knowledge-chat` 请求中传 `rerank_model_id`，或把该模型设为租户默认。
6. 验证：日志出现 `selection_mode=cross_encoder`；检索 API 响应的 `meta.rerank` 有完整诊断。

## 精度参数

```yaml
conversation:
  enable_rerank: true
  rerank_top_k: 30
  rerank_threshold: 0.3
  rerank_min_keep: 4
  rerank_elbow_floor: 0.35
  rerank_relative_floor: 0.55
  rerank_llm_fallback: true
  rerank_llm_model_id: ""      # 空则用请求的 ChatModelID
  rerank_llm_max_candidates: 20
  rerank_llm_timeout_ms: 10000
  rerank_llm_keep_top: 3
  rerank_llm_passage_chars: 600
  expand_neighbors_max_rank: 10
```

- `rerank_elbow_floor`：最终分断崖系数；`0.35` 表示保留 top×0.35 以上的块。负值关闭。
- `rerank_min_keep`：肘部至少保留数；不能把上下文砍到少于该值。负值关闭。
- `rerank_relative_floor`：仅 `score_fallback` 使用的相对分位。负值关闭。
- `rerank_llm_keep_top`：LLM 判官可能误杀金块，按检索分保留前 N 条。负数关闭。
- `expand_neighbors_max_rank`：只对前 N 条短块做邻块扩展。负值关闭，`0` 用默认 10。

## 全灭降级

聊天管线设置 `FallbackKeepTop=5`：当所有候选都低于阈值（含降级阈值与 top1 兜底）时，保留复合分最高、且模型分 > 0 的最多 5 条，`outcome=all_below_threshold_kept`。LLM 档另有 `AlwaysKeepTop=3`，按检索分补回被 judge 剔除的头部块，元数据 `kept_by=always_keep_top`。检索 API 保持 `FallbackKeepTop=0`，但无模型时会走确定性选择而不是空结果。
