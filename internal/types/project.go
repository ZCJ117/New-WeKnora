package types

import (
	"strings"
	"time"

	"gorm.io/gorm"
)

// Project 是一个工作空间内的知识组织单元，用于隔离"项目专属"知识。
// 每个 KnowledgeBase 至多属于一个 Project（project_id 可空=通用）。
type Project struct {
	ID          string         `json:"id" gorm:"type:varchar(36);primaryKey"`
	TenantID    uint64         `json:"tenant_id" gorm:"index;not null"`
	Name        string         `json:"name" gorm:"type:varchar(255);not null"`
	Description string         `json:"description" gorm:"type:text"`
	Color       string         `json:"color" gorm:"type:varchar(32)"`
	CreatedBy   string         `json:"created_by" gorm:"type:varchar(36);index"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"deleted_at" gorm:"index"`
}

// TableName 固定表名。
func (Project) TableName() string { return "projects" }

// Normalize 去除名称首尾空白。
func (p *Project) Normalize() {
	if p == nil {
		return
	}
	p.Name = strings.TrimSpace(p.Name)
	p.Description = strings.TrimSpace(p.Description)
}

// FilterKnowledgeBaseIDsByProject 按项目作用域过滤请求的 KB 集合。
//
//	projectByKB: kb_id -> 该 KB 的 project_id（nil 表示通用 KB）
//	activeProjectID: 当前项目；"" 表示"仅通用"上下文
//
// 规则：
//
//	activeProjectID == ""  → 只保留 projectByKB[kb]==nil 的通用 KB
//	activeProjectID != ""  → 保留 projectByKB[kb]==nil 或 *projectByKB[kb]==activeProjectID
//	projectByKB 中查不到的 kb（未知/已删）→ 视为越界丢弃
//
// allowed 保持 requested 的原顺序。
func FilterKnowledgeBaseIDsByProject(
	requested []string,
	projectByKB map[string]*string,
	activeProjectID string,
) (allowed, dropped []string) {
	for _, kbID := range requested {
		if kbID == "" {
			continue
		}
		pid, known := projectByKB[kbID]
		if !known {
			dropped = append(dropped, kbID)
			continue
		}
		if pid == nil {
			allowed = append(allowed, kbID)
			continue
		}
		if activeProjectID != "" && *pid == activeProjectID {
			allowed = append(allowed, kbID)
			continue
		}
		dropped = append(dropped, kbID)
	}
	return allowed, dropped
}
