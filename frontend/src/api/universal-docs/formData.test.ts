import assert from 'node:assert/strict'
import test from 'node:test'

import { buildFileFormData, buildFolderFormData } from './formData'

test('buildFileFormData appends file and optional fileName', () => {
  const file = new File(['x'], 'a.md')
  const fd = buildFileFormData(file, 'docs/a.md')
  assert.equal(fd.get('file'), file)
  assert.equal(fd.get('fileName'), 'docs/a.md')
})

test('buildFileFormData omits empty fileName', () => {
  const file = new File(['x'], 'a.md')
  const fd = buildFileFormData(file)
  assert.equal(fd.get('fileName'), null)
})

test('buildFolderFormData appends paired files/relativePaths and folderName', () => {
  const f1 = new File(['x'], 'a.md')
  const f2 = new File(['y'], 'b.md')
  const fd = buildFolderFormData(
    [{ file: f1, relativePath: 'docs/a.md' }, { file: f2, relativePath: 'docs/sub/b.md' }],
    'docs',
  )
  const files = fd.getAll('file')
  const paths = fd.getAll('relativePath')
  assert.equal(files.length, 2)
  assert.deepEqual(paths, ['docs/a.md', 'docs/sub/b.md'])
  assert.equal(fd.get('folderName'), 'docs')
})
