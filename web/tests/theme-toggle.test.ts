// 亮色主题与快捷切换：象牙白画布、页头里的唯一开关、首帧不闪暗色。
//
// 失败场景：主题只存在于 CSS，用户没有任何入口；或入口只切 class 不写存储，
// 刷新后回到暗色；或首帧永远按暗色画，亮色用户每次刷新闪一下。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let ThemeProvider: any, Page: any
let renderer: ReactTestRenderer | undefined

const storage = new Map<string, string>()
const rootClasses = new Set<string>(['dark'])
const saved = {
  window: Object.getOwnPropertyDescriptor(globalThis, 'window'),
  document: Object.getOwnPropertyDescriptor(globalThis, 'document'),
  localStorage: Object.getOwnPropertyDescriptor(globalThis, 'localStorage'),
}

const read = (path: string) => readFile(fileURLToPath(new URL(`../${path}`, import.meta.url)), 'utf8')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const theme = await server.ssrLoadModule('/packages/theme/src/index.ts')
  ThemeProvider = theme.ThemeProvider
  Page = (await server.ssrLoadModule('/src/components/Page.tsx')).Page

  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => { storage.set(key, value) },
    },
  })
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      localStorage: globalThis.localStorage,
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      documentElement: {
        classList: {
          add: (name: string) => { rootClasses.add(name) },
          remove: (name: string) => { rootClasses.delete(name) },
          toggle: (name: string, on: boolean) => { if (on) rootClasses.add(name); else rootClasses.delete(name) },
        },
        style: {},
      },
      addEventListener() {},
      removeEventListener() {},
    },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
  rootClasses.clear()
  rootClasses.add('dark')
})

after(async () => {
  for (const [name, descriptor] of [['window', saved.window], ['document', saved.document], ['localStorage', saved.localStorage]] as const) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else Reflect.deleteProperty(globalThis, name)
  }
  await server.close()
})

const toggle = () => renderer!.root.findByProps({ 'data-testid': 'theme-toggle' })

async function mount() {
  await act(async () => {
    renderer = create(React.createElement(
      ThemeProvider,
      null,
      React.createElement(Page, { title: '概览' }, '正文'),
    ))
  })
}

test('the light canvas is ivory, not the old cool grey', async () => {
  const css = await read('src/app.css')
  assert.match(css, /:root \{[^}]*--background: #faf6ec;/s, 'the light canvas is warm ivory white')
  assert.match(css, /:root \{[^}]*--card: #fffdf6;/s, 'cards are a warm white above the ivory canvas')
  assert.match(css, /:root \{[^}]*--ink-3: #6b6458;/s, 'the light ink ladder is warm, not blue-grey')
  // 暗色仍是产品主面，没有被亮色覆盖。
  assert.match(css, /\.dark \{[^}]*--background: #0a0c10;/s)
})

test('the header carries the one switch and names the state it goes to', async () => {
  await mount()
  assert.equal(toggle().props['aria-label'], '切换到亮色')
  assert.equal(toggle().props.title, '切换到亮色')
})

test('the switch flips the class, persists it, and flips back', async () => {
  await mount()
  assert.equal(rootClasses.has('dark'), true)
  await act(async () => { toggle().props.onClick() })
  assert.equal(rootClasses.has('dark'), false, 'light removes the dark class')
  assert.equal(storage.get('aspect-theme'), 'light', 'the choice survives a reload')
  assert.equal(toggle().props['aria-label'], '切换到暗色', 'the label now names the opposite state')

  await act(async () => { toggle().props.onClick() })
  assert.equal(rootClasses.has('dark'), true)
  assert.equal(storage.get('aspect-theme'), 'dark')
})

test('the first frame honours a saved light choice before React mounts', async () => {
  const html = await read('index.html')
  assert.match(html, /localStorage\.getItem\('aspect-theme'\) === 'light'/, 'the bootstrap reads the same storage key as ThemeProvider')
  assert.match(html, /document\.documentElement\.classList\.remove\('dark'\)/, 'a saved light choice removes the dark class before paint')
  assert.match(html, /media="\(prefers-color-scheme: light\)" content="#faf6ec"/, 'the mobile browser chrome follows the ivory canvas')
})
