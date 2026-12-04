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

聊天管线设置 `FallbackKeepTop=5`：当所有候选都低于阈值（含降级阈值与 top1 兜底）时，保留复合分最高、且模型分 > 0 的最多 5 条，`outcome=all_below_threshold_kept`，避免整轮检索因阈值全灭而返回空。实现上由 `PipelineRequest.RerankFallbackKeepTop` 传递，聊天请求设为 5，检索 API 保持 0；共享的 `PluginRerank` 只读取该字段，不自行设置默认值。
