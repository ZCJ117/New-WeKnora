import { get, put, del, postUpload } from '@/utils/request'
import { buildFileFormData, buildFolderFormData } from './formData'

export interface UniversalDocBatchView {
  id: string
  batch_kind: 'file' | 'folder'
  display_name: string
  document_count: number
  bound_kb_ids: string[]
  created_at: string
}

export function listUniversalBatches() {
  return get<UniversalDocBatchView[]>('/api/v1/universal-docs')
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

export function setUniversalBindings(batchId: string, kbIds: string[]) {
  return put(`/api/v1/universal-docs/${batchId}/bindings`, { target_kb_ids: kbIds })
}

export function deleteUniversalBatch(batchId: string) {
  return del(`/api/v1/universal-docs/${batchId}`)
}
