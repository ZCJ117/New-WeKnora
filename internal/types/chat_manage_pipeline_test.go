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
