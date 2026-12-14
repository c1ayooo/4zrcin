import { test } from 'node:test'
import assert from 'node:assert/strict'
import { sortReviewsNewestFirst } from '../src/lib/claim.ts'
import type { FactReview } from '../src/lib/types.ts'

test('claim review ordering copies instead of reordering the caller list', () => {
  const reviews = [
    { id: 'old', fact_id: 'f_1', verdict: 'pass', created_at: '2026-11-10T00:00:00Z' },
    { id: 'new', fact_id: 'f_1', verdict: 'pass', created_at: '2026-11-12T00:00:00Z' },
  ] as FactReview[]
  const sorted = sortReviewsNewestFirst(reviews)
  assert.deepEqual(sorted.map((review) => review.id), ['new', 'old'])
  assert.deepEqual(reviews.map((review) => review.id), ['old', 'new'])
  assert.notEqual(sorted, reviews)
})

