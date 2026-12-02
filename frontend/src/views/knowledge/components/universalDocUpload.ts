export type UploadSelection =
  | { kind: 'none' }
  | { kind: 'file'; file: File }
  | { kind: 'folder'; folderName: string; files: { file: File; relativePath: string }[] }

/**
 * Classifies a file-picker selection. A folder picker stamps every File with
 * webkitRelativePath; a plain picker leaves it empty. Mirrors how the KB page
 * distinguishes the two (folder upload = relative-path-qualified fileName).
 */
export function describeUploadSelection(files: File[]): UploadSelection {
  if (files.length === 0) return { kind: 'none' }
  const first = files[0] as File & { webkitRelativePath?: string }
  if (first.webkitRelativePath) {
    return {
      kind: 'folder',
      folderName: first.webkitRelativePath.split('/')[0] || 'folder',
      files: files.map(f => ({
        file: f,
        relativePath: (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name,
      })),
    }
  }
  return { kind: 'file', file: first }
}
