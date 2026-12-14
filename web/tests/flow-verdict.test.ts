// The fence's judgment reads differently depending on whether it was
// enforced: a shadow block is bookkeeping, not a wall. The badge and the
// detail text carry that distinction, and a honeypot hit names its signature.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let trafficLib: typeof import('../src/lib/traffic.ts')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  trafficLib = await server.ssrLoadModule('/src/lib/traffic.ts')
})

after(async () => {
  await server?.close()
})

test('a shadow block is a muted shadow badge, never a real block', () => {
  const badge = trafficLib.verdictBadge({ action: 'block', shadow: true })
  assert.equal(badge?.label, '影子·拦截')
  assert.equal(badge?.variant, 'muted')
  const enforced = trafficLib.verdictBadge({ action: 'block' })
  assert.equal(enforced?.label, '拦截')
  assert.equal(enforced?.variant, 'danger')
})

test('record and review badges stay distinct, an unknown action shows nothing', () => {
  assert.equal(trafficLib.verdictBadge({ action: 'review' })?.variant, 'warning')
  assert.equal(trafficLib.verdictBadge({ action: 'record' })?.variant, 'muted')
  assert.equal(trafficLib.verdictBadge({ action: 'deny' }), null)
})
