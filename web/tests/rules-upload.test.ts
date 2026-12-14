// The upload panel is explicit by contract: every entry the server did not
// import comes back with its own verdict and reason, a conflict keeps the
// file selected so the operator can resolve it by re-sending with overwrite,
// and a clean upload clears the form. Rendered against a stubbed API, with
// the upload URL captured so the query contract (name, overwrite) is checked.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let Rules: React.ComponentType
let ConfirmProvider: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

const uploads: string[] = []
let uploadReport: unknown = { imported: 0, skipped: 0, conflicts: 0, files: [] }

const KIND = { id: 'pocs', label: 'POC', extensions: ['.yaml', '.yml'], format: 'nuclei 模板，单文档或列表；身份是 id', layout: 'pocs/<文件名>.yaml', identity: 'id', builtin_content: true, category: false }

const globals = globalThis as Record<string, any>
const saved: Record<string, any> = {}
const noop = () => {}

before(async () => {
  installFormElementShim()
  for (const key of ['window', 'document', 'fetch', 'HTMLFormElement']) saved[key] = globals[key]
  globals.window = {
    location: { pathname: '/g/rules', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    addEventListener: noop,
    removeEventListener: noop,
    dispatchEvent: noop,
    setInterval: () => 0,
    clearInterval: noop,
    setTimeout: (fn: () => void, ms?: number) => setTimeout(fn, ms),
    clearTimeout: (id: any) => clearTimeout(id),
    requestAnimationFrame: (fn: () => void) => { fn(); return 0 },
    cancelAnimationFrame: noop,
  }
  globals.document = {
    visibilityState: 'visible',
    addEventListener: noop,
    removeEventListener: noop,
  }
  globals.fetch = async (url: string) => {
    const path = String(url)
    if (path.includes('/api/rules/upload')) {
      uploads.push(path)
      return new Response(JSON.stringify(uploadReport), {
        status: 200,
        headers: { 'content-type': 'application/json' },
      })
    }
    let body: unknown = {}
    if (path.startsWith('/api/rules/kinds')) body = { kinds: [KIND] }
    else if (path.startsWith('/api/rules/status')) body = { reported: false }
    else if (path.startsWith('/api/rules')) body = { rules: [], matched: 0, builtin: { pocs: 0 } }
    return new Response(JSON.stringify(body), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    })
  }

  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Rules = (await server.ssrLoadModule('/src/views/Rules.tsx')).Rules
  ConfirmProvider = (await server.ssrLoadModule('/packages/ui/src/index.ts')).ConfirmProvider
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  uploads.length = 0
  uploadReport = { imported: 0, skipped: 0, conflicts: 0, files: [] }
})

after(async () => {
  await server?.close()
  for (const [key, value] of Object.entries(saved)) globals[key] = value
})

async function mount(): Promise<void> {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Rules)))
  })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
}

function byTestId(id: string): any {
  return renderer!.root.findAll((node: any) => node.props?.['data-testid'] === id)[0]
}

function markup(): string {
  return JSON.stringify(renderer!.toJSON())
}

function pickFile(name = 'poc.yaml'): void {
  const input = renderer!.root.findAll((node: any) => node.type === 'input' && node.props.type === 'file')[0]
  assert.ok(input, 'the panel needs a file input')
  act(() => input.props.onChange({ target: { files: [new File(['id: x\n'], name)] } }))
}

async function clickUpload(): Promise<void> {
  await act(async () => { byTestId('rule-upload').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
}

test('a clean upload posts the file name and reports every verdict', async () => {
  uploadReport = {
    imported: 1, skipped: 1, conflicts: 0,
    paths: ['pocs/demo.yaml'],
    files: [
      { source: 'demo.yaml', target: 'pocs/demo.yaml', action: 'imported' },
      { source: 'README.md', action: 'skipped', reason: '跳过非 YAML 文件' },
    ],
  }
  await mount()
  pickFile()
  await clickUpload()
  assert.equal(uploads.length, 1)
  assert.match(uploads[0], /name=poc\.yaml/)
  assert.ok(!uploads[0].includes('overwrite'), 'no overwrite flag on a first send')
  const report = byTestId('rule-upload-report')
  assert.ok(report, 'the report renders')
  const text = markup()
  assert.match(text, /已导入/)
  assert.match(text, /跳过/)
  assert.match(text, /跳过非 YAML 文件/, 'the reason the server gave is shown as it is')
  assert.ok(!text.includes('覆盖冲突并重传'), 'nothing to overwrite here')
  // A clean upload clears the form: the send button is disabled again.
  assert.equal(byTestId('rule-upload').props.disabled, true)
})

test('a conflict keeps the file and re-sends it with the overwrite flag', async () => {
  uploadReport = {
    imported: 0, skipped: 0, conflicts: 1,
    files: [
      { source: 'demo.yaml', target: 'pocs/demo.yaml', action: 'conflict',
        reason: '已存在同 id 但内容不同的规则，需要勾选覆盖', duplicate_of: 'pocs/demo.yaml' },
    ],
  }
  await mount()
  pickFile()
  await clickUpload()
  assert.match(markup(), /冲突/)
  assert.match(markup(), /需要勾选覆盖/)
  const overwrite = byTestId('rule-upload-overwrite')
  assert.ok(overwrite, 'the conflict offers the overwrite re-send')
  // The file stays selected: the re-send must be possible without re-picking.
  assert.equal(byTestId('rule-upload').props.disabled, false)

  uploadReport = { imported: 1, skipped: 0, conflicts: 0, files: [
    { source: 'demo.yaml', target: 'pocs/demo.yaml', action: 'imported', reason: '已按覆盖写入 pocs/demo.yaml' },
  ] }
  await act(async () => { overwrite.props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  assert.equal(uploads.length, 2)
  assert.match(uploads[1], /overwrite=true/, 'the re-send carries the explicit overwrite')
  assert.ok(!markup().includes('覆盖冲突并重传'), 'a resolved upload closes the offer')
})
