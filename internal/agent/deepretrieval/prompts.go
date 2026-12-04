package deepretrieval

import "fmt"

func zeroNudge(query string) string {
	if query == "" {
		query = "the last query"
	}
	return fmt.Sprintf(
		`Search %q returned 0 chunks. Change strategy: use keyword mode with an exact identifier or proper noun; split the question into smaller sub-questions; try a synonym; or call list_documents first to locate the right document. Do not repeat the same query.`,
		query,
	)
}

func lowScoreNudge(query string, score, min float64) string {
	if query == "" {
		query = "the last query"
	}
	return fmt.Sprintf(
		`The best result for %q scored %.2f, below the evidence threshold %.2f. Use the entity's original wording or a more specific term; call read_document(context=k) to read the neighbouring chunks; or switch between hybrid and keyword mode. Do not repeat the same query.`,
		query, score, min,
	)
}

func noCitationNudge() string {
	return `The draft does not cite a chunk from this turn. Keep only claims backed by retrieved evidence and add a chunk:// handle for each, or continue retrieving. A document handle alone is not enough: cite the chunk that contains the claim.`
}

func failedNudge(query string) string {
	if query == "" {
		query = "the last retrieval attempt"
	}
	return fmt.Sprintf(
		`Retrieval failed for %q. Try a different retrieval mode or narrow the scope; do not repeat the identical call.`,
		query,
	)
}

const degradeInstruction = `Tools are now disabled. Answer only the parts supported by the evidence already retrieved, and cite each factual claim with a chunk:// handle. Add a separate section titled "资料不足 / 未找到" that states what is still missing, which queries were already run, and which sources were hit. Do not invent sources or fill gaps from world knowledge. Do not call tools.`

const stopInstruction = `Retrieval is complete. Answer from the evidence already collected, citing each factual claim with a chunk:// handle. If some requested detail is not supported by the evidence, say so explicitly in a separate "资料不足 / 未找到" section. Do not call tools.`

func templateDegrade(queries []string) string {
	searched := "(none)"
	if len(queries) > 0 {
		searched = fmt.Sprintf("%q", queries)
	}
	return fmt.Sprintf(
		"知识库中未找到足够信息来回答这个问题。\n\n已检索的查询：%s\n\n停止原因：检索预算耗尽或证据不再增长。",
		searched,
	)
}
