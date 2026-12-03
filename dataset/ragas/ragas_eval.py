#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
RAGAS 端到端评测工具（针对运行中的 WeKnora 实例）

三步走（在脚本所在目录执行）:
  1. python ragas_eval.py gen     # 从知识库分块自动出题        -> testset.jsonl
  2. python ragas_eval.py ask     # 让 WeKnora 逐题回答并采集    -> results.jsonl
  3. python ragas_eval.py score   # RAGAS 五项指标打分           -> ragas_report.csv
  或一步到位: python ragas_eval.py all

依赖安装:
  pip install -i https://pypi.org/simple ragas==0.4.4 langchain-openai requests rapidfuzz datasets

使用前必须修改:
  - EMAIL / PASSWORD：你在 WeKnora 网页端注册的账号
可选:
  - 环境变量 DEEPSEEK_API_KEY：用 DeepSeek 当 RAGAS 裁判（不设则用环境变量 ZHIPU_API_KEY 的 glm-4-flash）
  - 环境变量 ZHIPU_API_KEY：向量模型 embedding-3 需要（必填）
"""

import asyncio
import json
import os
import re
import sys

# Windows 下 RAGAS 内部异步调用需要 Selector 事件循环，否则会报 "Event loop is closed"
if sys.platform == "win32":
    asyncio.set_event_loop_policy(asyncio.WindowsSelectorEventLoopPolicy())

import requests

# ============================== 配置 ==============================
BASE = os.environ.get("WEKNORA_BASE", "http://localhost:8080/api/v1")
EMAIL = os.environ.get("WEKNORA_EMAIL", "")
PASSWORD = os.environ.get("WEKNORA_PASSWORD", "")
KB_NAME = os.environ.get("WEKNORA_KB", "Claude code指南大全")
NOUT = int(os.environ.get("RAGAS_NOUT", "10"))

# 裁判 LLM（打分用）：有 DEEPSEEK_API_KEY 用 DeepSeek，否则回退智谱 GLM
JUDGE_DEEPSEEK = dict(
    model="deepseek-flash",
    base_url="https://api.deepseek.com/v1",
    api_key=os.environ.get("DEEPSEEK_API_KEY", ""),
)
JUDGE_GLM = dict(
    model="glm-4-flash",
    base_url="https://open.bigmodel.cn/api/paas/v4",
    api_key=os.environ.get("ZHIPU_API_KEY", ""),
)

# 向量模型（answer_relevancy / answer_correctness 需要）
EMB = dict(
    model="embedding-3",
    base_url="https://open.bigmodel.cn/api/paas/v4",
    api_key=os.environ.get("ZHIPU_API_KEY", ""),
)
# =================================================================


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


def judge_config():
    return JUDGE_DEEPSEEK if JUDGE_DEEPSEEK["api_key"] else JUDGE_GLM


def login():
    if not EMAIL or not PASSWORD:
        sys.exit("请先在脚本顶部填写 EMAIL / PASSWORD")
    s = requests.Session()
    r = s.post(f"{BASE}/auth/login",
               json={"email": EMAIL, "password": PASSWORD}, timeout=30)
    r.raise_for_status()
    s.headers["Authorization"] = "Bearer " + r.json()["token"]
    return s


def find_kb(s):
    r = s.get(f"{BASE}/knowledge-bases", timeout=30)
    r.raise_for_status()
    kbs = r.json()["data"]
    for kb in kbs:
        if KB_NAME in kb["name"]:
            return kb
    sys.exit(f"没找到知识库 {KB_NAME!r}，现有: {[kb['name'] for kb in kbs]}")


def list_paged(s, url, params):
    """按分页拉取列表接口的全部数据（data 为数组、total 为总数）"""
    out, page = [], 1
    while True:
        r = s.get(url, params={**params, "page": page, "page_size": 100}, timeout=60)
        r.raise_for_status()
        j = r.json()
        out.extend(j.get("data") or [])
        if page * 100 >= (j.get("total") or len(out)):
            return out
        page += 1


def cmd_gen():
    """① 从知识库的分块内容生成测试题（RAGAS TestsetGenerator，原生接口）"""
    if not EMB["api_key"]:
        sys.exit("缺少 ZHIPU_API_KEY 环境变量（生成器需要向量模型）")
    s = login()
    kb = find_kb(s)
    print(f"知识库：{kb['name']} ({kb['id']})")

    ks = [k for k in list_paged(s, f"{BASE}/knowledge-bases/{kb['id']}/knowledge", {})
          if k.get("parse_status") == "completed"]
    print(f"已解析文档：{len(ks)} 篇")

    from langchain_core.documents import Document

    docs = []
    for k in ks:
        try:
            chunks = list_paged(s, f"{BASE}/chunks/{k['id']}", {"chunk_type": "text"})
        except Exception as e:  # noqa: BLE001
            print(f"  跳过 {k.get('title')}: {e}")
            continue
        chunks = [c for c in chunks if len((c.get("content") or "").strip()) >= 50]
        if not chunks:
            continue
        # 均匀抽样分块，保证出题覆盖整篇文档（长文档不从头截断）
        step = max(1, len(chunks) // 15)
        picked = chunks[::step][:15]
        text = "\n\n".join((c.get("content") or "").strip() for c in picked)
        docs.append(Document(page_content=text[:12000],
                             metadata={"title": k.get("title", "")}))
        if len(docs) >= 15:  # 文档太多会很慢，取前 15 篇足够
            break
    if not docs:
        sys.exit("可用文本文档太少，无法自动出题；请手动编写 testset.jsonl"
                 "（每行一个 {\"user_input\": 问题, \"reference\": 标准答案}）")
    print(f"使用 {len(docs)} 篇文档生成 {NOUT} 道题（约需几分钟）...")

    from openai import OpenAI
    from ragas.embeddings import embedding_factory
    from ragas.llms import llm_factory
    from ragas.testset import TestsetGenerator

    j = judge_config()
    gen_llm = llm_factory(j["model"],
                          client=OpenAI(api_key=j["api_key"], base_url=j["base_url"]),
                          max_tokens=8192, temperature=0)  # 推理模型需要更大的输出预算
    gen_emb = embedding_factory("openai", model=EMB["model"],
                                client=OpenAI(api_key=EMB["api_key"],
                                              base_url=EMB["base_url"]))
    generator = TestsetGenerator(llm=gen_llm, embedding_model=gen_emb)
    ts = generator.generate_with_langchain_docs(docs, testset_size=NOUT)
    df = ts.to_pandas()
    df[["user_input", "reference", "reference_contexts"]].to_json(
        "testset.jsonl", orient="records", lines=True, force_ascii=False)
    print(f"已生成 {len(df)} 题 -> testset.jsonl")
    print(df[["user_input", "reference"]].to_string(max_colwidth=60))


def ask_one(s, session_id, kb_id, question, clean=True):
    """调 knowledge-chat，解析 SSE：answer 事件=答案增量，references 事件=检索到的块"""
    answer_parts, contexts = [], []
    with s.post(f"{BASE}/knowledge-chat/{session_id}",
                json={"query": question, "knowledge_base_ids": [kb_id]},
                stream=True, timeout=600) as resp:
        resp.raise_for_status()
        for raw in resp.iter_lines():
            line = raw.decode("utf-8", errors="ignore")
            if not line.startswith("data:"):
                continue
            try:
                ev = json.loads(line[5:].strip())
            except json.JSONDecodeError:
                continue
            t = ev.get("response_type")
            if t == "answer":
                answer_parts.append(ev.get("content", ""))
            elif t == "references":
                for ref in ev.get("knowledge_references") or []:
                    contexts.append(ref.get("content", ""))
            elif t == "complete":
                break
    answer = "".join(answer_parts)
    return (clean_answer_text(answer) if clean else answer), contexts


def cmd_ask():
    """② 逐题调用 WeKnora 问答，采集 答案 + 检索上下文"""
    s = login()
    kb = find_kb(s)
    with open("testset.jsonl", encoding="utf-8") as f:
        items = [json.loads(line) for line in f if line.strip()]
    items = limit_items(items, LIMIT)

    r = s.post(f"{BASE}/sessions",
               json={"title": "ragas-eval", "description": ""}, timeout=30)
    r.raise_for_status()
    session_id = r.json()["data"]["id"]

    results = []
    for i, it in enumerate(items, 1):
        q = it["user_input"]
        answer, contexts = ask_one(s, session_id, kb["id"], q)
        results.append({"user_input": q, "response": answer,
                        "retrieved_contexts": contexts,
                        "reference": it.get("reference", "")})
        print(f"[{i}/{len(items)}] {q} -> 答案 {len(answer)} 字, 上下文 {len(contexts)} 块")
        with open(results_path(), "w", encoding="utf-8") as f:  # 边跑边存，中断不丢
            for x in results:
                f.write(json.dumps(x, ensure_ascii=False) + "\n")
    print(f"已保存 {results_path()}")


def cmd_score():
    """③ RAGAS 五项指标打分"""
    from datasets import Dataset
    from langchain_openai import ChatOpenAI, OpenAIEmbeddings
    from ragas import evaluate
    from ragas.embeddings import LangchainEmbeddingsWrapper
    from ragas.llms import LangchainLLMWrapper
    from ragas.metrics import (AnswerCorrectness, AnswerRelevancy, ContextPrecision,
                               ContextRecall, Faithfulness)

    with open(results_path(), encoding="utf-8") as f:
        rows = [json.loads(line) for line in f if line.strip()]
    for row in rows:
        row["response"] = clean_answer_text(row.get("response") or "")
    if not rows:
        sys.exit(f"{results_path()} 为空，请先运行 ask")

    ds = Dataset.from_list([{
        "user_input": r["user_input"], "response": r["response"],
        "retrieved_contexts": r["retrieved_contexts"], "reference": r["reference"],
    } for r in rows])

    j = judge_config()
    print(f"裁判模型: {j['model']} ({j['base_url']})")
    judge_llm = LangchainLLMWrapper(ChatOpenAI(
        model=j["model"], base_url=j["base_url"], api_key=j["api_key"],
        temperature=0, max_tokens=8192))
    judge_emb = LangchainEmbeddingsWrapper(OpenAIEmbeddings(
        model=EMB["model"], base_url=EMB["base_url"], api_key=EMB["api_key"],
        check_embedding_ctx_length=False))

    from ragas.run_config import RunConfig

    result = evaluate(
        ds,
        # strictness=1: DeepSeek 不支持 n>1，默认 strictness=3 会偶发 400 错误
        metrics=[Faithfulness(), AnswerRelevancy(strictness=1), ContextPrecision(),
                 ContextRecall(), AnswerCorrectness()],
        llm=judge_llm, embeddings=judge_emb,
        raise_exceptions=False,  # 单题失败跳过，不中止整轮
        # deepseek-flash 是推理模型、响应慢，默认 180 秒超时太紧（context_precision 会全部超时）
        run_config=RunConfig(timeout=600, max_retries=3, max_workers=8),
    )
    print(result)
    df = result.to_pandas()
    df.to_csv(report_path(), index=False, encoding="utf-8-sig")
    print(df.mean(numeric_only=True))
    print(f"每题明细 -> {report_path()}")


def cmd_all():
    cmd_gen()
    cmd_ask()
    cmd_score()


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
