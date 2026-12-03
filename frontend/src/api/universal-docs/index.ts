import { get, getDown, put, del, postUpload } from '@/utils/request'
import { buildFileFormData, buildFolderFormData } from './formData'

export interface UniversalDocBatchView {
  id: string
  batch_kind: 'file' | 'folder'
  display_name: string
  document_count: number
  bound_kb_ids: string[]
  created_at: string
  // Explicit members of a file batch, so the download action needs no extra
  // round trip. Folder batches resolve membership by prefix and omit this.
  document_ids?: string[]
  creator_id?: string
  creator_name?: string
  owner_tenant_id?: number
  owner_tenant_name?: string
  // True when another workspace published this batch through a shared KB;
  // such batches are read-only in the panel.
  from_shared?: boolean
}

// One document inside a batch. The fields mirror the knowledge columns the
// 本空间 card list already reads, so the panel can reuse its preview path.
export interface UniversalDocDocumentView {
  id: string
  knowledge_base_id: string
  title: string
  file_name: string
  file_type: string
  file_size: number
  parse_status: string
  enable_status: string
  relative_path: string
  created_at: string
  updated_at: string
  uploader_id?: string
  uploader_name?: string
}

export function listUniversalBatches() {
  return get<UniversalDocBatchView[]>('/api/v1/universal-docs')
}

export function listUniversalBatchDocuments(batchId: string) {
  return get<UniversalDocDocumentView[]>(`/api/v1/universal-docs/${batchId}/documents`)
}

export function uploadUniversalFile(
  file: File,
  fileName?: string,
  onProgress?: (e: any) => void,
  config?: { signal?: AbortSignal },
) {
  return postUpload('/api/v1/universal-docs/file', buildFileFormData(file, fileName), onProgress, config)
}

export function uploadUniversalFolder(
  files: { file: File; relativePath: string }[],
  folderName: string,
  onProgress?: (e: any) => void,
) {
  return postUpload('/api/v1/universal-docs/folder', buildFolderFormData(files, folderName), onProgress)
}

// Folder batches download as a ZIP with their inner structure preserved; the
// endpoint reuses the knowledge-base batch-download helpers (本空间 parity).
export function downloadUniversalBatch(batchId: string): Promise<Blob> {
  return getDown(`/api/v1/universal-docs/${encodeURIComponent(batchId)}/download`)
}

export function setUniversalBindings(batchId: string, kbIds: string[]) {
  return put(`/api/v1/universal-docs/${batchId}/bindings`, { target_kb_ids: kbIds })
}

export function deleteUniversalBatch(batchId: string) {
  return del(`/api/v1/universal-docs/${batchId}`)
}
