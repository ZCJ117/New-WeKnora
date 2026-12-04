# Deep Retrieval acceptance run

Create two agents in the editor with the same KB, chat model and rerank model:
- `deep-retrieval` with the default budget and fixed tool subset;
- `smart-reasoning` with `search_knowledge`, `read_document`, `list_documents`, `ask_user`.

Then run, from `dataset/ragas`:

```bash
# RAGAS context_recall / answer_relevancy (existing 9 questions)
WEKNORA_AGENT_ID=<deep-agent-id> python ragas_eval.py ask --tag deep
WEKNORA_AGENT_ID=<deep-agent-id> python ragas_eval.py score --tag deep
WEKNORA_AGENT_ID=<smart-agent-id> python ragas_eval.py ask --tag smart
WEKNORA_AGENT_ID=<smart-agent-id> python ragas_eval.py score --tag smart

# 12 multi-hop / compare / ambiguous / unanswerable probes
python run_probes.py --agent-id <deep-agent-id> --probes deep_probes.jsonl --tag deep
python run_probes.py --agent-id <smart-agent-id> --probes deep_probes.jsonl --tag smart
```

Acceptance: `context_recall(deep) - context_recall(smart) >= 0.10`,
`answer_relevancy(deep) - answer_relevancy(smart) >= 0.05`, at least 8/12
probes improved or equal, zero fabricated citations, both unanswerable probes
state "资料不足/未找到", p95 retrieval wall clock <= 45s, p95 end-to-end <= 90s.
