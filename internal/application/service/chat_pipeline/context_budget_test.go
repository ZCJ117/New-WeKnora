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
