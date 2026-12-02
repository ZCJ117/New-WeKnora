import { defineStore } from 'pinia'
import { listProjects, createProject, updateProject, deleteProject } from '@/api/projects'
import type { Project } from '@/types/project'

// Persisted across reloads so a page refresh keeps the active project context.
const STORAGE_KEY = 'weknora_current_project'

function loadPersisted(): string | null {
  try {
    const v = localStorage.getItem(STORAGE_KEY)
    return v && v.length > 0 ? v : null
  } catch {
    return null
  }
}

export const useProjectStore = defineStore('project', {
  state: () => ({
    projects: [] as Project[],
    // null = 通用（universal-only）上下文；非空 = 当前项目作用域。
    currentProjectId: loadPersisted() as string | null,
    loading: false,
  }),
  getters: {
    currentProject(state): Project | null {
      return state.projects.find((p) => p.id === state.currentProjectId) ?? null
    },
    projectNameById(state) {
      return (id: string | null | undefined): string => {
        if (!id) return ''
        return state.projects.find((p) => p.id === id)?.name ?? ''
      }
    },
  },
  actions: {
    setCurrentProject(id: string | null) {
      this.currentProjectId = id
      try {
        if (id) localStorage.setItem(STORAGE_KEY, id)
        else localStorage.removeItem(STORAGE_KEY)
      } catch {
        /* ignore quota/private mode */
      }
    },
    async fetchProjects() {
      this.loading = true
      try {
        const res: any = await listProjects()
        this.projects = (res?.data ?? []) as Project[]
        // Drop a persisted selection that no longer exists (deleted elsewhere).
        if (this.currentProjectId && !this.projects.some((p) => p.id === this.currentProjectId)) {
          this.setCurrentProject(null)
        }
      } finally {
        this.loading = false
      }
    },
    async createProject(payload: { name: string; description?: string; color?: string }) {
      await createProject(payload)
      await this.fetchProjects()
    },
    async updateProject(id: string, payload: { name: string; description?: string; color?: string }) {
      await updateProject(id, payload)
      await this.fetchProjects()
    },
    async deleteProject(id: string) {
      await deleteProject(id)
      if (this.currentProjectId === id) this.setCurrentProject(null)
      await this.fetchProjects()
    },
  },
})
