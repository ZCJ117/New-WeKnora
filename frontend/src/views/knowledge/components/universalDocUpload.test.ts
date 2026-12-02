import assert from 'node:assert/strict'
import test from 'node:test'

import { describeUploadSelection } from './universalDocUpload'

test('single plain file resolves to a file upload', () => {
  const f = new File(['x'], 'a.md')
  const sel = describeUploadSelection([f])
  assert.equal(sel.kind, 'file')
  assert.equal(sel.file, f)
})

test('webkitRelativePath files resolve to a folder upload with root name', () => {
  const a = Object.assign(new File(['x'], 'a.md'), { webkitRelativePath: 'docs/a.md' })
  const b = Object.assign(new File(['y'], 'b.md'), { webkitRelativePath: 'docs/sub/b.md' })
  const sel = describeUploadSelection([a, b])
  assert.equal(sel.kind, 'folder')
  assert.equal(sel.folderName, 'docs')
  assert.deepEqual(sel.files.map(x => x.relativePath), ['docs/a.md', 'docs/sub/b.md'])
})

test('empty selection resolves to none', () => {
  assert.equal(describeUploadSelection([]).kind, 'none')
})
