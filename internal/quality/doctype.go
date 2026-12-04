package quality

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// InferInput carries the signals used to resolve a document's Diátaxis type.
type InferInput struct {
	UserType  string // CustomMetadata.type
	ModelType string // Profile.DocType
	Title     string // Knowledge.Title
}

// InferDocType resolves the type in priority order: user override > model
// label > heuristic > generic.
func InferDocType(outline *types.Outline, in InferInput) (docType, source string) {
	if t := mapDocType(in.UserType); t != "" {
		return t, types.QualityDocTypeSourceUser
	}
	if t := mapDocType(in.ModelType); t != "" {
		return t, types.QualityDocTypeSourceModel
	}
	if t := heuristicDocType(outline, in.Title); t != "" {
		return t, types.QualityDocTypeSourceHeuristic
	}
	return types.QualityDocTypeGeneric, types.QualityDocTypeSourceDefault
}

// mapDocType normalizes an English/Chinese label onto a Diátaxis type.
func mapDocType(label string) string {
	s := strings.ToLower(strings.TrimSpace(label))
	if s == "" {
		return ""
	}
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(s, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("tutorial", "教程", "入门", "getting started"):
		return types.QualityDocTypeTutorial
	case contains("how-to", "howto", "操作指南", "操作", "guide", "manual", "手册", "步骤"):
		return types.QualityDocTypeHowTo
	case contains("reference", "api", "参数", "参考", "字段", "错误码"):
		return types.QualityDocTypeReference
	case contains("explanation", "concept", "概念", "原理", "背景", "说明", "概述", "overview"):
		return types.QualityDocTypeExplanation
	}
	return ""
}

// heuristicDocType guesses from the title and heading text. Only fires when a
// signal is unambiguous; otherwise returns "" so the caller falls back to generic.
func heuristicDocType(outline *types.Outline, title string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(title))
	if outline != nil {
		for _, h := range outline.Headings {
			b.WriteString(" ")
			b.WriteString(strings.ToLower(h.Text))
		}
	}
	text := b.String()
	contains := func(keys ...string) bool {
		for _, k := range keys {
			if strings.Contains(text, k) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("学习目标", "适用读者", "环境准备", "示例步骤", "教程", "入门"):
		return types.QualityDocTypeTutorial
	case contains("前置条件", "操作步骤", "故障处理", "步骤", "配置", "安装"):
		return types.QualityDocTypeHowTo
	case contains("参数", "字段", "返回", "错误码", "定义", "api"):
		return types.QualityDocTypeReference
	case contains("背景", "核心概念", "工作原理", "使用场景", "原理", "概念"):
		return types.QualityDocTypeExplanation
	}
	return ""
}
