package types

import "testing"

func TestQueryIntentNeedsKBRetrieval(t *testing.T) {
	tests := []struct {
		name   string
		intent QueryIntent
		want   bool
	}{
		{name: "knowledge base search", intent: IntentKBSearch, want: true},
		{name: "clarification", intent: IntentClarification, want: true},
		{name: "summarize", intent: IntentSummarize, want: false},
		{name: "web search is handled by ChatManage", intent: IntentWebSearch, want: false},
		{name: "greeting", intent: IntentGreeting, want: false},
		{name: "chitchat", intent: IntentChitchat, want: false},
		{name: "image only", intent: IntentImageOnly, want: false},
		{name: "document only", intent: IntentDocOnly, want: false},
		{name: "empty intent defaults to retrieval", intent: "", want: true},
		{name: "unknown intent", intent: QueryIntent("unknown"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.intent.NeedsKBRetrieval(); got != tt.want {
				t.Errorf("NeedsKBRetrieval() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestChatManageCloneCopiesRerankFallbackKeepTop(t *testing.T) {
	original := &ChatManage{PipelineRequest: PipelineRequest{
		RerankFallbackKeepTop: ChatRerankFallbackKeepTop,
	}}
	if got := original.Clone().RerankFallbackKeepTop; got != ChatRerankFallbackKeepTop {
		t.Fatalf("Clone() RerankFallbackKeepTop = %d, want %d", got, ChatRerankFallbackKeepTop)
	}
}

func TestChatManageNeedsRetrieval(t *testing.T) {
	universalTarget := &SearchTarget{
		Type:              SearchTargetTypeKnowledge,
		KnowledgeBaseID:   "hidden-kb",
		UniversalDocsByKB: map[string][]string{"kb1": {"ud1"}},
	}
	tests := []struct {
		name             string
		intent           QueryIntent
		webSearchEnabled bool
		searchTargets    SearchTargets
		want             bool
	}{
		{name: "knowledge base search", intent: IntentKBSearch, want: true},
		{name: "summarize", intent: IntentSummarize, want: false},
		{name: "web search enabled", intent: IntentWebSearch, webSearchEnabled: true, want: true},
		{name: "web search disabled", intent: IntentWebSearch, webSearchEnabled: false, want: false},
		{
			name:          "chitchat with bound universal docs still retrieves",
			intent:        IntentChitchat,
			searchTargets: SearchTargets{universalTarget},
			want:          true,
		},
		{
			name:          "greeting with bound universal docs still retrieves",
			intent:        IntentGreeting,
			searchTargets: SearchTargets{universalTarget},
			want:          true,
		},
		{
			name:          "web search disabled stays off with universal docs",
			intent:        IntentWebSearch,
			searchTargets: SearchTargets{universalTarget},
			want:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chat := &ChatManage{
				PipelineRequest: PipelineRequest{
					WebSearchEnabled: tt.webSearchEnabled,
					SearchTargets:    tt.searchTargets,
				},
				PipelineState: PipelineState{Intent: tt.intent},
			}
			if got := chat.NeedsRetrieval(); got != tt.want {
				t.Errorf("NeedsRetrieval() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestChatManageCloneCopiesPrecisionConfig(t *testing.T) {
	original := &ChatManage{PipelineRequest: PipelineRequest{
		EnableRerank:           true,
		RerankMinKeep:          4,
		RerankElbowFloor:       0.35,
		RerankRelativeFloor:    0.55,
		RerankLLMFallback:      true,
		RerankLLMModelID:       "chat-1",
		RerankLLMMaxCandidates: 20,
		RerankLLMTimeout:       10,
		RerankLLMKeepTop:       3,
		RerankLLMPassageChars:  600,
		ExpandNeighborsMaxRank: 10,
	}}
	got := original.Clone()
	if !got.EnableRerank || got.RerankMinKeep != 4 || got.RerankElbowFloor != 0.35 ||
		got.RerankRelativeFloor != 0.55 || !got.RerankLLMFallback ||
		got.RerankLLMModelID != "chat-1" || got.RerankLLMMaxCandidates != 20 ||
		got.RerankLLMTimeout != 10 || got.RerankLLMKeepTop != 3 ||
		got.RerankLLMPassageChars != 600 || got.ExpandNeighborsMaxRank != 10 {
		t.Fatalf("Clone() lost precision config: %+v", got.PipelineRequest)
	}
}
