import os
import torch
import uvicorn
from fastapi import FastAPI, HTTPException
from pydantic import BaseModel
from transformers import AutoModelForSequenceClassification, AutoTokenizer
from typing import List

MODEL_PATH = os.environ.get("RERANK_MODEL_PATH", "BAAI/bge-reranker-v2-m3")
DEVICE = os.environ.get("RERANK_DEVICE", "auto")
BATCH_SIZE = max(1, int(os.environ.get("RERANK_BATCH_SIZE", "16")))
MAX_DOCUMENTS = max(1, int(os.environ.get("RERANK_MAX_DOCUMENTS", "200")))
MAX_DOCUMENT_CHARS = max(1, int(os.environ.get("RERANK_MAX_DOCUMENT_CHARS", "8000")))
MAX_LENGTH = max(128, int(os.environ.get("RERANK_MAX_LENGTH", "512")))

app = FastAPI(title="WeKnora Reranker", version="2.0.0")
tokenizer = None
model = None
device = None


class RerankRequest(BaseModel):
    query: str
    documents: List[str]


class DocumentInfo(BaseModel):
    text: str


class RankResult(BaseModel):
    index: int
    document: DocumentInfo
    score: float
    relevance_score: float


class RerankResponse(BaseModel):
    results: List[RankResult]


@app.on_event("startup")
def load_model():
    global tokenizer, model, device
    if DEVICE == "auto":
        device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    else:
        device = torch.device(DEVICE)
    try:
        tokenizer = AutoTokenizer.from_pretrained(MODEL_PATH)
        model = AutoModelForSequenceClassification.from_pretrained(MODEL_PATH)
    except Exception as err:
        raise RuntimeError(
            f"failed to load reranker from RERANK_MODEL_PATH={MODEL_PATH!r} "
            f"(local dir or Hugging Face Hub ID): {err}"
        ) from err
    model.to(device)
    model.eval()
    print(f"reranker loaded: path={MODEL_PATH} device={device} batch={BATCH_SIZE}")


def score_documents(query: str, documents: List[str]) -> List[float]:
    pairs = [[query, doc] for doc in documents]
    scores: List[float] = []
    with torch.inference_mode():
        for start in range(0, len(pairs), BATCH_SIZE):
            batch = pairs[start:start + BATCH_SIZE]
            inputs = tokenizer(
                [pair[0] for pair in batch],
                [pair[1] for pair in batch],
                padding=True, truncation=True,
                return_tensors="pt", max_length=MAX_LENGTH,
            ).to(device)
            logits = model(**inputs, return_dict=True).logits.view(-1).float()
            scores.extend(torch.sigmoid(logits).cpu().tolist())
    return scores


@app.post("/rerank", response_model=RerankResponse)
def rerank_endpoint(request: RerankRequest):
    if not request.documents:
        return {"results": []}
    if len(request.documents) > MAX_DOCUMENTS:
        raise HTTPException(status_code=413, detail=f"too many documents: {len(request.documents)} > {MAX_DOCUMENTS}")
    documents = [doc[:MAX_DOCUMENT_CHARS] for doc in request.documents]
    scores = score_documents(request.query, documents)
    results = [
        RankResult(index=i, document=DocumentInfo(text=documents[i]),
                   score=scores[i], relevance_score=scores[i])
        for i in range(len(documents))
    ]
    results.sort(key=lambda r: r.score, reverse=True)
    return {"results": results}


@app.get("/health")
def health():
    return {
        "status": "ok" if model is not None else "loading",
        "model_path": MODEL_PATH,
        "device": str(device) if device is not None else None,
        "batch_size": BATCH_SIZE,
        "max_documents": MAX_DOCUMENTS,
    }


@app.get("/")
def read_root():
    return {"service": "WeKnora Reranker", "health": "/health", "rerank": "/rerank"}


if __name__ == "__main__":
    uvicorn.run(app, host=os.environ.get("RERANK_HOST", "0.0.0.0"),
                port=int(os.environ.get("RERANK_PORT", "8000")))
