// 主题与系列：象牙白画布、页头里的唯一入口、十套系列配色、首帧不闪暗色。
//
// 失败场景：主题只存在于 CSS，用户没有任何入口；入口只切 class 不写存储，
// 刷新后回到暗色；系列切了不落库、或只换一处颜色；首帧永远按暗色画，亮色
// 用户每次刷新闪一下。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let ThemeProvider: any, Page: any, SERIES: any
let renderer: ReactTestRenderer | undefined

const storage = new Map<string, string>()
const rootClasses = new Set<string>(['dark'])
const dataset: Record<string, string> = {}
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
  SERIES = theme.SERIES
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
          contains: (name: string) => rootClasses.has(name),
          toggle: (name: string, on: boolean) => { if (on) rootClasses.add(name); else rootClasses.delete(name) },
        },
        dataset,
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
  for (const key of Object.keys(dataset)) delete dataset[key]
})

after(async () => {
  for (const [name, descriptor] of [['window', saved.window], ['document', saved.document], ['localStorage', saved.localStorage]] as const) {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else Reflect.deleteProperty(globalThis, name)
  }
  await server.close()
})

const trigger = () => renderer!.root.findByProps({ 'data-testid': 'theme-toggle' })

async function mount() {
  await act(async () => {
    renderer = create(React.createElement(
      ThemeProvider,
      null,
      React.createElement(Page, { title: '概览' }, '正文'),
    ))
  })
}

async function openMenu() {
  await mount()
  await act(async () => { trigger().props.onClick() })
  return renderer!.root.findByProps({ 'data-testid': 'theme-menu' })
}

test('the light canvas is cold white, not warm ivory', async () => {
  const css = await read('src/app.css')
  assert.match(css, /:root \{[^}]*--background: #f2f5f9;/s, 'the light canvas is cold white')
  assert.match(css, /:root \{[^}]*--card: #ffffff;/s, 'cards are pure white above the cold canvas')
  assert.match(css, /:root \{[^}]*--ink-3: #5c6875;/s, 'the light ink ladder is cool grey-blue')
  // 暗色仍是产品主面，没有被亮色覆盖。
  assert.match(css, /\.dark \{[^}]*--background: #05070a;/s)
})

test('the header carries one entry that names the current theme and series', async () => {
  await mount()
  assert.equal(trigger().props['aria-haspopup'], 'dialog')
  assert.equal(trigger().props['aria-expanded'], false)
  // 图标按钮不带悬浮中文提示：可访问名留给读屏器，鼠标悬停不该弹一段说明。
  assert.equal(trigger().props.title, undefined, 'no hover tooltip on the theme button')
  assert.equal(trigger().props['aria-label'], '主题：暗色 · 06 FORGE 视界熔炉')
})

test('the menu lists both 明暗 and all ten series that the big screen ships', async () => {
  const menu = await openMenu()
  assert.ok(menu, 'the trigger opens the menu')
  assert.equal(SERIES.length, 10)
  for (const series of SERIES) {
    assert.ok(renderer!.root.findByProps({ 'data-testid': `series-${series.id}` }), `menu carries ${series.id}`)
  }
  assert.ok(renderer!.root.findByProps({ 'data-testid': 'theme-mode-light' }))
  assert.ok(renderer!.root.findByProps({ 'data-testid': 'theme-mode-dark' }))
  const checked = renderer!.root.findByProps({ 'data-testid': 'series-forge' })
  assert.equal(checked.props['aria-pressed'], true, 'the default series is forge')
})

test('the menu shows codes and glyphs; Chinese stays in accessible names', async () => {
  await openMenu()
  // react-test-renderer's JSON is the visible tree: props like aria-label are
  // deliberately not part of it, so this checks what an operator actually sees.
  const findMenu = (node: any): any => {
    if (!node || typeof node !== 'object') return null
    if (node.props?.['data-testid'] === 'theme-menu') return node
    for (const child of node.children ?? []) {
      const found = findMenu(child)
      if (found) return found
    }
    return null
  }
  const visibleText = (node: any, out: string[] = []): string[] => {
    if (node === null || node === undefined || typeof node === 'boolean') return out
    if (typeof node === 'string' || typeof node === 'number') { out.push(String(node)); return out }
    if (Array.isArray(node)) { node.forEach((child) => visibleText(child, out)); return out }
    if (typeof node === 'object') visibleText(node.children, out)
    return out
  }
  const menu = findMenu(renderer!.toJSON())
  assert.ok(menu, 'the menu is in the rendered tree')
  const text = visibleText(menu).join(' ')
  assert.doesNotMatch(text, /[\u4e00-\u9fa5]/, 'the menu carries no visible Chinese captions')
  assert.match(text, /01\s*OPS/, 'series rows keep their number and code')
  assert.equal(renderer!.root.findByProps({ 'data-testid': 'series-forge' }).props['aria-label'], '系列 06 FORGE 视界熔炉')
  assert.equal(renderer!.root.findByProps({ 'data-testid': 'theme-mode-light' }).props['aria-label'], '亮色')
})

test('the light/dark buttons flip the class and persist the choice', async () => {
  await mount()
  assert.equal(rootClasses.has('dark'), true)
  // 菜单收起时按钮不存在：先打开。
  await act(async () => { trigger().props.onClick() })
  await act(async () => { renderer!.root.findByProps({ 'data-testid': 'theme-mode-light' }).props.onClick() })
  assert.equal(rootClasses.has('dark'), false, 'light removes the dark class')
  assert.equal(storage.get('aspect-theme'), 'light', 'the choice survives a reload')
  assert.equal(trigger().props['aria-label'], '主题：亮色 · 06 FORGE 视界熔炉')

  await act(async () => { renderer!.root.findByProps({ 'data-testid': 'theme-mode-dark' }).props.onClick() })
  assert.equal(rootClasses.has('dark'), true)
  assert.equal(storage.get('aspect-theme'), 'dark')
})

test('picking a series writes data-series and the storage key', async () => {
  await openMenu()
  await act(async () => { renderer!.root.findByProps({ 'data-testid': 'series-spider' }).props.onClick() })
  assert.equal(dataset.series, 'spider', 'the palette follows the root attribute')
  assert.equal(storage.get('aspect-series'), 'spider', 'the choice survives a reload')
  assert.equal(renderer!.root.findByProps({ 'data-testid': 'series-spider' }).props['aria-pressed'], true)
  assert.equal(trigger().props['aria-label'], '主题：暗色 · 02 SPIDER 蛛网战术')

  await act(async () => { renderer!.root.findByProps({ 'data-testid': 'series-ion' }).props.onClick() })
  assert.equal(dataset.series, 'ion')
  assert.equal(storage.get('aspect-series'), 'ion')
})

test('every series carries paired light and dark accent values', async () => {
  const css = await read('src/app.css')
  for (const series of SERIES) {
    assert.match(css, new RegExp(`\\[data-series='${series.id}'\\] \\{[^}]*--primary:`), `${series.id} has a light accent`)
    assert.match(css, new RegExp(`html\\.dark\\[data-series='${series.id}'\\][^}]*--primary:`), `${series.id} has a dark accent`)
  }
  assert.match(css, /\[data-series='forge'\] \{[^}]*--primary: #0b5f8a;/, 'forge light stays the base ice blue')
  assert.match(css, /html\.dark\[data-series='forge'\][^}]*--primary: #9cd0ff;/, 'forge dark stays the base ice blue')
})

test('the first frame honours saved light and series before React mounts', async () => {
  const html = await read('index.html')
  assert.match(html, /localStorage\.getItem\('aspect-theme'\) === 'light'/, 'the bootstrap reads the same storage key as ThemeProvider')
  assert.match(html, /document\.documentElement\.classList\.remove\('dark'\)/, 'a saved light choice removes the dark class before paint')
  assert.match(html, /localStorage\.getItem\('aspect-series'\)/, 'the bootstrap reads the series key too')
  assert.match(html, /document\.documentElement\.dataset\.series = series/, 'the saved series lands on the root before React mounts')
  assert.match(html, /media="\(prefers-color-scheme: light\)" content="#f2f5f9"/, 'the mobile browser chrome follows the cold canvas')
})
