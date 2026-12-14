// `cn()` class-merge contract.
//
// Failure being guarded: `cn()` used the default `tailwind-merge` tables, which
// do not know the Tailwind v4 custom theme names in `app.css` (`text-ui`,
// `text-stat`, `text-ink-2`, …). A caller override then kept BOTH declarations
// (`cn('text-ui', 'text-[13px]')` emitted both classes) and the winner was CSS
// bundle order, not the caller's intent — visibly wrong on every component that
// accepts a `className` override over a ramp/ink class.
//
// Boundary: only custom names registered in `web/packages/theme/src/utils.ts`
// are pinned here. Stock Tailwind groups (h-*, bg-card, …) are covered by the
// library's own tests; this suite guards the registration, not tailwind-merge.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { cn } from '../packages/theme/src/utils.ts'

test('a caller font-size override wins over the ramp class it replaces', () => {
  // Before the fix this returned 'text-ui text-[13px]' — two font-size
  // declarations, resolved by CSS order.
  assert.equal(cn('text-ui', 'text-[13px]'), 'text-[13px]')
  assert.equal(cn('text-eyebrow', 'text-stat'), 'text-stat')
  assert.equal(cn('text-[13px]', 'text-ui'), 'text-ui')
})

test('text-meta joins the font-size group (and body-lg is gone from the ramp)', () => {
  // meta (11/16, no tracking) was added as eyebrow's tracking-free twin;
  // body-lg was removed — zero call sites, and 15px is h4's job. A missing
  // registration would keep both font-size declarations on a conflict.
  assert.equal(cn('text-meta', 'text-ui'), 'text-ui')
  assert.equal(cn('text-ui', 'text-meta'), 'text-meta')
  assert.equal(cn('text-meta', 'text-eyebrow'), 'text-eyebrow')
})

test('ramp names do not swallow ink colour classes (different groups)', () => {
  assert.equal(cn('text-ui', 'text-ink-2'), 'text-ui text-ink-2')
})

test('ink colour classes conflict-resolve within their own group', () => {
  assert.equal(cn('text-ink', 'text-ink-3'), 'text-ink-3')
})

test('control heights keep the token override contract', () => {
  // ThemeToggle replaces the Button `icon` size via className; both are height
  // classes so only the caller's value may survive.
  assert.equal(
    cn('h-[var(--zrcin-control,36px)] w-[var(--zrcin-control,36px)]', 'h-9 w-9'),
    'h-9 w-9',
  )
  assert.equal(
    cn('h-[var(--zrcin-control,36px)] w-[var(--zrcin-control,36px)]', 'h-4 w-4', 'shrink-0'),
    'h-4 w-4 shrink-0',
  )
})

test('stock utilities keep their default merge behaviour', () => {
  assert.equal(cn('bg-surface-2', 'bg-card'), 'bg-card')
  assert.equal(cn('rounded-md', 'rounded-lg'), 'rounded-lg')
  assert.equal(cn('px-2.5', 'p-4'), 'p-4')
})
