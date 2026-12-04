package quality

import "strings"

// RulesetVersion is bumped whenever rule semantics change so stale reports can
// be identified for re-evaluation.
const RulesetVersion = 1

// defaultRequiredSections is the built-in Diátaxis section template per type.
var defaultRequiredSections = map[string][]string{
	"tutorial":    {"学习目标", "适用读者", "环境准备", "示例步骤", "预期结果", "下一步"},
	"how-to":      {"目标", "适用范围", "前置条件", "操作步骤", "结果验证", "故障处理", "相关文档"},
	"reference":   {"定义", "参数", "约束", "示例", "错误码", "来源"},
	"explanation": {"背景", "核心概念", "工作原理", "使用场景", "限制", "相关概念"},
}

// sectionSynonyms maps a canonical required section to the headings that count
// as fulfilling it (lower-cased, matched by containment).
var sectionSynonyms = map[string][]string{
	"学习目标": {"学习目标", "学习目的", "learning objectives", "objectives"},
	"适用读者": {"适用读者", "目标读者", "读者", "audience"},
	"环境准备": {"环境准备", "准备工作", "环境要求", "prerequisites", "requirements"},
	"示例步骤": {"示例步骤", "示例", "步骤", "examples", "steps"},
	"预期结果": {"预期结果", "结果", "expected result"},
	"下一步":  {"下一步", "后续", "next steps"},
	"目标":   {"目标", "目的", "goal", "objective"},
	"适用范围": {"适用范围", "适用场景", "scope"},
	"前置条件": {"前置条件", "先决条件", "准备工作", "prerequisites"},
	"操作步骤": {"操作步骤", "步骤", "操作流程", "steps", "procedure"},
	"结果验证": {"结果验证", "验证", "verification"},
	"故障处理": {"故障处理", "常见问题", "排障", "troubleshooting"},
	"相关文档": {"相关文档", "参考资料", "相关", "related"},
	"定义":   {"定义", "概念", "definition"},
	"参数":   {"参数", "字段", "parameters", "fields"},
	"约束":   {"约束", "限制", "constraints"},
	"示例":   {"示例", "例子", "example"},
	"错误码":  {"错误码", "错误", "异常", "error codes", "errors"},
	"来源":   {"来源", "出处", "sources"},
	"背景":   {"背景", "概述", "background", "overview"},
	"核心概念": {"核心概念", "概念", "key concepts"},
	"工作原理": {"工作原理", "原理", "how it works"},
	"使用场景": {"使用场景", "应用场景", "use cases"},
	"限制":   {"限制", "注意事项", "limitations"},
	"相关概念": {"相关概念", "related concepts"},
}

// requiredSectionsFor returns the section template for docType, preferring a
// KB override when present.
func requiredSectionsFor(docType string, override map[string][]string) []string {
	if override != nil {
		if s, ok := override[docType]; ok && len(s) > 0 {
			return s
		}
	}
	return defaultRequiredSections[docType]
}

// sectionSatisfied reports whether any heading text matches the required
// section (by synonym, containment, case-insensitive).
func sectionSatisfied(headings []string, required string) bool {
	return sectionFirstMatch(headings, required) >= 0
}

// sectionFirstMatch returns the index of the first heading that satisfies the
// required section, or -1 when none matches.
func sectionFirstMatch(headings []string, required string) int {
	syns := sectionSynonyms[required]
	if len(syns) == 0 {
		syns = []string{required}
	}
	for i, h := range headings {
		lh := strings.ToLower(strings.TrimSpace(h))
		for _, syn := range syns {
			if strings.Contains(lh, strings.ToLower(syn)) {
				return i
			}
		}
	}
	return -1
}
