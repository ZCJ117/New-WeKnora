export function buildFileFormData(file: File, fileName?: string): FormData {
  const fd = new FormData()
  fd.append('file', file)
  if (fileName) fd.append('fileName', fileName)
  return fd
}

export function buildFolderFormData(
  files: { file: File; relativePath: string }[],
  folderName: string,
): FormData {
  const fd = new FormData()
  for (const { file, relativePath } of files) {
    fd.append('file', file)
    fd.append('relativePath', relativePath)
  }
  fd.append('folderName', folderName)
  return fd
}
