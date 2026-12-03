import type { UniversalDocBatchView } from '@/api/universal-docs'

export interface UniversalBatchGroups {
  own: UniversalDocBatchView[]
  shared: UniversalDocBatchView[]
  display: UniversalDocBatchView[]
}

// Own batches render first, then batches other workspaces published through a
// bound KB. Order inside each group keeps the server's created_at DESC.
export function splitUniversalBatches(batches: UniversalDocBatchView[]): UniversalBatchGroups {
  const own = batches.filter(b => !b.from_shared)
  const shared = batches.filter(b => b.from_shared)
  return { own, shared, display: [...own, ...shared] }
}

// Binding and deletion are owner-only; published batches are read-only.
export function canManageUniversalBatch(batch: UniversalDocBatchView): boolean {
  return !batch.from_shared
}
