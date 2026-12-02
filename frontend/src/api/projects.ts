import { get, post, put, del } from '@/utils/request'
import type { Project } from '@/types/project'

export function listProjects() {
  return get('/api/v1/projects')
}

export function createProject(payload: { name: string; description?: string; color?: string }) {
  return post('/api/v1/projects', payload)
}

export function getProject(id: string) {
  return get(`/api/v1/projects/${id}`)
}

export function updateProject(id: string, payload: { name: string; description?: string; color?: string }) {
  return put(`/api/v1/projects/${id}`, payload)
}

export function deleteProject(id: string) {
  return del(`/api/v1/projects/${id}`)
}

export type { Project }
