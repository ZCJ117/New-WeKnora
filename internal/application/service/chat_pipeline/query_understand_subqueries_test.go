package chatpipeline

import (
	"reflect"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestParseStructuredQueryOutputSubQueries(t *testing.T) {
	out, ok := parseStructuredQueryOutput(
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":[" ab ","bcd","ab"," ","cdef","ghij"]}`)
	if !ok {
		t.Fatal("expected structured output to parse")
	}
	want := []string{"ab", "bcd", "cdef"}
	if !reflect.DeepEqual(out.SubQueries, want) {
		t.Fatalf("SubQueries = %#v, want %#v", out.SubQueries, want)
	}
}

func TestParseStructuredQueryOutputSubQueriesSingleString(t *testing.T) {
	out, ok := parseStructuredQueryOutput(
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":"solo"}`)
	if !ok {
		t.Fatal("expected structured output to parse")
	}
	if !reflect.DeepEqual(out.SubQueries, []string{"solo"}) {
		t.Fatalf("SubQueries = %#v", out.SubQueries)
	}
}

func TestQueryUnderstandDropsSubQueriesWhenDisabled(t *testing.T) {
	cm := &types.ChatManage{}
	cm.EnableQueryDecomposition = false
	(&PluginQueryUnderstand{}).parseOutput(cm,
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":["ab"]}`)
	if len(cm.SubQueries) != 0 {
		t.Fatalf("SubQueries = %#v, want empty", cm.SubQueries)
	}
}

func TestQueryUnderstandKeepsSubQueriesWhenEnabled(t *testing.T) {
	cm := &types.ChatManage{}
	cm.EnableQueryDecomposition = true
	(&PluginQueryUnderstand{}).parseOutput(cm,
		`{"rewrite_query":"q","intent":"kb_search","sub_queries":["ab","bcd"]}`)
	if !reflect.DeepEqual(cm.SubQueries, []string{"ab", "bcd"}) {
		t.Fatalf("SubQueries = %#v", cm.SubQueries)
	}
}
