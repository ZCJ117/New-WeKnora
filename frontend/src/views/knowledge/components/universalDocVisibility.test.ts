import assert from 'node:assert/strict'
import test from 'node:test'

import type { UniversalDocBatchView } from '@/api/universal-docs'
import { canManageUniversalBatch, splitUniversalBatches } from './universalDocVisibility'

function batch(id: string, fromShared = false): UniversalDocBatchView {
  return {
    id,
    batch_kind: 'file',
    display_name: id,
    document_count: 1,
    bound_kb_ids: [],
    created_at: '',
    from_shared: fromShared,
  }
}

test('own batches render before shared batches', () => {
  const groups = splitUniversalBatches([batch('mine'), batch('theirs', true), batch('mine-2')])
  assert.deepEqual(groups.own.map(b => b.id), ['mine', 'mine-2'])
  assert.deepEqual(groups.shared.map(b => b.id), ['theirs'])
  assert.deepEqual(groups.display.map(b => b.id), ['mine', 'mine-2', 'theirs'])
})

test('only own batches are manageable', () => {
  assert.equal(canManageUniversalBatch(batch('mine')), true)
  assert.equal(canManageUniversalBatch(batch('theirs', true)), false)
})
