import assert from 'node:assert/strict'
import test from 'node:test'

import { mergeBindableKbs } from './universalDocBindSources'

test('own KBs come first, temporary and duplicate ids are skipped', () => {
  const merged = mergeBindableKbs(
    [
      { id: 'kb1', name: 'Mine' },
      { id: 'kb1', name: 'Mine dup' },
      { id: 'hidden', name: 'Hidden', is_temporary: true },
    ],
    [],
  )
  assert.deepEqual(merged, [{ id: 'kb1', name: 'Mine' }])
})

test('only editor/admin shares are bindable and carry the org name', () => {
  const merged = mergeBindableKbs(
    [{ id: 'kb1', name: 'Mine' }],
    [
      { knowledge_base: { id: 'kb1', name: 'Mine' }, org_name: 'Org', permission: 'editor' },
      { knowledge_base: { id: 'kb2', name: 'Shared' }, org_name: 'Org', permission: 'editor' },
      { knowledge_base: { id: 'kb3', name: 'Readonly' }, org_name: 'Org', permission: 'viewer' },
    ],
  )
  assert.deepEqual(merged, [
    { id: 'kb1', name: 'Mine' },
    { id: 'kb2', name: 'Shared', orgName: 'Org' },
  ])
})
