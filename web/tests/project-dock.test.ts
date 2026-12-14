// Bottom dock contract: four icon-only shortcuts, one active page marker, and
// no glass decoration. The dock must stay a plain card so it can sit over a
// dense project page without stealing the accent or hiding a text label.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let ProjectDock: any
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  ProjectDock = (await server.ssrLoadModule('/src/components/ProjectDock.tsx')).ProjectDock
})

after(async () => {
  await act(async () => { renderer?.unmount() })
  await server.close()
})

function visibleText(node: any): string {
  if (node === null || node === undefined || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(visibleText).join('')
  return visibleText(node.children)
}

test('the dock carries four named icons and marks only the current page', async () => {
  let selected = ''
  let created = 0
  await act(async () => {
    renderer = create(React.createElement(ProjectDock, {
      view: 'runs',
      onSelect: (view: string) => { selected = view },
      onCreateIntent: () => { created += 1 },
    }))
  })
  const root = renderer!.root
  const dock = root.find((node) => node.props['data-testid'] === 'project-dock')
  assert.ok(dock)
  assert.equal(visibleText(dock), '')
  const buttons = root.findAllByType('button')
  assert.deepEqual(buttons.map((node) => node.props['aria-label']), ['概览', '图谱', '会话', '新建意图'])
  const current = buttons.filter((node) => node.props['aria-current'] === 'page')
  assert.deepEqual(current.map((node) => node.props['aria-label']), ['会话'])
  assert.match(String(current[0]!.props.className), /zrcin-dock-active/)
  assert.equal(root.findAll((node) => String(node.props.className ?? '').includes('backdrop-blur')).length, 0)

  await act(async () => { buttons[0]!.props.onClick() })
  await act(async () => { buttons[3]!.props.onClick() })
  assert.equal(selected, 'overview')
  assert.equal(created, 1)
})
