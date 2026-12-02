/**
 * Project 是一个工作空间内的知识组织单元，用于隔离"项目专属"知识。
 * 每个 KnowledgeBase 至多属于一个 Project（project_id 为空=通用）。
 * 检索时以当前项目为作用域：项目专属 KB + 通用 KB，杜绝跨项目串数据。
 */
export interface Project {
  id: string
  tenant_id: number
  name: string
  description?: string
  color?: string
  created_by?: string
  created_at?: string
  updated_at?: string
}
