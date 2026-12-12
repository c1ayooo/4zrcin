// 运行态势是普通项目页：侧栏与项目导航照常显示，大屏填满内容区；只有按 F
// （或页内「全屏」）才进入沉浸态。2026-12-09 起不再嵌 vendored iframe：面板
// 由 React 直接按 ForgePayload 渲染，版式与 FORGE 页 1:1。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

const listeners: Record<string, Set<(event: any) => void>> = {}
const emit = (type: string, event: any) => {
  for (const fn of listeners[type] ?? []) fn(event)
}

let server: Awaited<ReturnType<typeof createTestServer>>
let Situation: React.ComponentType<any>
let ForgeSituation: React.ComponentType<any>
let forgeGeometry: (typeof import('../src/situation/forge/ForgeSituation.tsx'))['forgeGeometry']

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Situation = (await server.ssrLoadModule('/src/views/Situation.tsx')).Situation
  const forge = await server.ssrLoadModule('/src/situation/forge/ForgeSituation.tsx')
  ForgeSituation = forge.ForgeSituation
  forgeGeometry = forge.forgeGeometry
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { href: 'http://console.test/p/fixture/?view=situation' },
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      setTimeout,
      clearTimeout,
      setInterval,
      clearInterval,
      addEventListener(type: string, fn: (event: any) => void) {
        ;(listeners[type] ||= new Set()).add(fn)
      },
      removeEventListener(type: string, fn: (event: any) => void) {
        listeners[type]?.delete(fn)
      },
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      visibilityState: 'visible',
      fullscreenElement: null,
      addEventListener(type: string, fn: (event: any) => void) {
        ;(listeners[type] ||= new Set()).add(fn)
      },
      removeEventListener(type: string, fn: (event: any) => void) {
        listeners[type]?.delete(fn)
      },
    },
  })
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  const documentDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'document')
  if (documentDescriptor && 'configurable' in documentDescriptor) {
    Object.defineProperty(globalThis, 'document', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'document')
  }
  await server.close()
})

const PAYLOAD = {
  generated_at: '2026-12-09T12:00:00+08:00',
  job: { id: 'P-DEMO', title: '演示项目', formName: 'PROJECT 项目账本', short: 'PROJECT' },
  phase: 'build',
  phaseLabel: '正在执行 · LIVE',
  intents: { running: 2, pending: 3, done: 5, total: 10 },
  agents: Array.from({ length: 8 }, (_, i) => ({
    id: `意图-${i + 1}`,
    role: 'executor',
    color: '#9cd0ff',
    status: i < 2 ? 'TX' : 'IDLE',
    task: '在跑',
    load: 0.5,
    ctx: 0.4,
    queue: 0,
  })),
  parts: Array.from({ length: 7 }, (_, i) => ({
    name: 'NOTE',
    en: `F-${i}`,
    task: `事实 ${i}`,
    agent: 'ledger',
    color: '#9cd0ff',
    status: 'DONE',
    progress: 1,
  })),
  findings: [{ id: 'f_1', title: '第一条事实', kind: 'note', t: '12:00:00', evidence: 3 }],
  tokens: [
    { label: 'commander', value: 100, ratio: 1 },
    { label: '合计', value: 100, ratio: 1 },
  ],
  kinds: [{ label: 'NOTE', value: 4, ratio: 1 }],
  telemetry: { abs: 10, forged: 4, deliv: 5, mass: 0.8, tokens: 100, vulns: 1, facts: 4, done: 5 },
  events: [{ t: '12:00:00', agent: 'fact', verb: 'CREATE', text: 'f_1', color: '#9cd0ff' }],
  deliveries: [{ t: '12:00:00', id: 'f_1', title: '第一条事实', d: 'note' }],
}

test('运行态势挂在内容区：侧栏保留、不嵌 iframe、挂载时不进入沉浸', async () => {
  const immersive: boolean[] = []
  let renderer: ReturnType<typeof create> | undefined
  await act(async () => {
    renderer = create(React.createElement(Situation, { onImmersiveChange: (open: boolean) => immersive.push(open) }))
  })
  const host = renderer!.root.findByProps({ 'data-testid': 'situation-forge' })
  assert.ok(host, '应渲染内容容器')
  assert.match(host.props.className, /relative h-full w-full/)
  assert.equal(
    renderer!.root.findAll((n) => typeof n.props.className === 'string' && n.props.className.includes('zrcin-page-header')).length,
    1,
    '大屏也必须有全站统一页头',
  )
  assert.equal(renderer!.root.findAllByType('iframe').length, 0, '不应再嵌 vendored iframe')
  assert.deepEqual(immersive, [], '挂载即全屏会让侧栏消失，默认必须是普通页')
  await act(async () => {
    renderer!.unmount()
  })
})

test('F 进入沉浸、Esc 退回，并向壳上报', async () => {
  const immersive: boolean[] = []
  let renderer: ReturnType<typeof create> | undefined
  await act(async () => {
    renderer = create(React.createElement(Situation, { onImmersiveChange: (open: boolean) => immersive.push(open) }))
  })
  await act(async () => {
    emit('keydown', { key: 'f', target: null, preventDefault() {} })
  })
  let host = renderer!.root.findByProps({ 'data-testid': 'situation-forge' })
  assert.match(host.props.className, /fixed inset-0 z-50/)
  assert.deepEqual(immersive, [true], '进入沉浸要上报给外壳去隐藏侧栏')
  await act(async () => {
    emit('keydown', { key: 'Escape', target: null, preventDefault() {} })
  })
  host = renderer!.root.findByProps({ 'data-testid': 'situation-forge' })
  assert.match(host.props.className, /relative h-full w-full/)
  assert.deepEqual(immersive, [true, false])
  await act(async () => {
    renderer!.unmount()
  })
})

test('大屏渲染星核、左右侧卡与底部遥测：星核标注卡已移除', async () => {
  let renderer: ReturnType<typeof create> | undefined
  await act(async () => {
    renderer = create(
      React.createElement(ForgeSituation, { payload: PAYLOAD, immersive: false, onToggleImmersive: () => {} }),
    )
  })
  const screen = renderer!.root.findByProps({ 'data-testid': 'forge-screen' })
  assert.ok(screen, '应渲染大屏')
  const texts = (node: any): string => {
    if (node == null) return ''
    if (typeof node === 'string') return node
    if (Array.isArray(node)) return node.map(texts).join('')
    return texts(node.children)
  }
  const body = texts(screen)
  assert.match(body, /P-DEMO/)
  assert.match(body, /f_1/, '事件流仍要落账本里的真实事件')
  assert.match(body, /TOKEN 消耗/, '底部遥测仍要保留')
  const hasClass = (n: any, cls: string) => typeof n.props.className === 'string' && n.props.className.split(' ').includes(cls)
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'col-l')).length, 1, '左侧运行意图卡片必须恢复')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'col-r')).length, 1, '右侧结果卡片必须恢复')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'ag')).length, 8, '左侧意图槽要用账本数据填回')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'pc')).length, 7, '右侧结果零件要用账本数据填回')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'pl')).length, 0, '星核上的零件标注卡必须移除')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'labels')).length, 0, '星核标注容器不应残留')
  assert.equal(renderer!.root.findAll((n) => hasClass(n, 'hd') || hasClass(n, 'strip')).length, 0, '原大屏顶部标题与统计行必须移除')
  assert.equal(renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-fullscreen').length, 1, '顶部只保留全屏按钮')
  const cores = renderer!.root.findAll((n) => n.props && 'leftPorts' in n.props)
  assert.equal(cores.length, 1, '星核仍应挂载')
  assert.equal(cores[0].props.parts.length, 7, '账本零件仍交给星核')
  await act(async () => {
    renderer!.unmount()
  })
})

// 失败原因：窄屏 CSS 把 .board 设为 display:none，旧测量仍去读它的 .stage，
// 拿到的矩形宽高全是 0，WebGL 星核因此没有中心与半径，只剩上下文字之间的空白。
// 边界：小于 760px 或宽高比小于 1.05 都算窄屏；窄屏不量侧卡，宽屏从左右卡片读端口。
test('窄屏几何：375/390 用整屏当舞台，不量侧卡片', () => {
  const stage = { getBoundingClientRect: () => ({ left: 0, top: 0, width: 0, height: 0 }) } as HTMLElement
  for (const [w, h] of [
    [375, 812],
    [390, 844],
  ] as const) {
    const fit = { clientWidth: w, clientHeight: h } as HTMLElement
    const geo = forgeGeometry(true, fit, stage, null, null, { x: 0, y: 0 })
    assert.deepEqual(geo, {
      stage: { x: 0, y: 0, w, h },
      left: null,
      right: null,
    })
  }
})

test('宽屏几何从左右卡片读取线束端口', () => {
  const stage = {
    getBoundingClientRect: () => ({ left: 100, top: 20, width: 900, height: 600 }),
  } as HTMLElement
  const port = (top: number, height: number, right: number) =>
    ({ getBoundingClientRect: () => ({ top, height, right }) }) as HTMLElement
  const agents = {
    querySelectorAll: () => [port(10, 20, 300), port(40, 20, 300)],
  } as HTMLElement
  const parts = {
    querySelectorAll: () => [port(15, 10, 900), port(35, 10, 900), port(55, 10, 900)],
  } as HTMLElement
  const geo = forgeGeometry(false, null, stage, agents, parts, { x: 10, y: 5 })
  assert.deepEqual(geo, {
    stage: { x: 90, y: 15, w: 900, h: 600 },
    left: { x: 290, ys: [15, 45], hs: [20, 20] },
    right: { x: 890, ys: [15, 35, 55], hs: [10, 10, 10] },
  })
})

test('light theme paints the star core on the same paper as the panels', () => {
  // Additive WebGL washes out on white, so light theme must not run it: the
  // canvas is cleared to paper and the core is drawn as 2D ink. The old dark
  // viewport clip is gone — a clipped dark rectangle would contradict the
  // light canvas the operator asked for.
  const forge = readFileSync(
    fileURLToPath(new URL('../src/situation/forge/forge.css', import.meta.url)),
    'utf8',
  )
  const core = readFileSync(
    fileURLToPath(new URL('../src/situation/forge/ForgeCore.tsx', import.meta.url)),
    'utf8',
  )
  assert.match(forge, /html:not\(\.dark\) \.forge-screen\{color-scheme:light\}/)
  assert.doesNotMatch(forge, /clip-path:inset\(var\(--forge-stage-y/, '深色星核视窗的裁剪必须移除')
  assert.match(forge, /html:not\(\.dark\) \.forge-screen \.vig\{[\s\S]*?rgba\(16,24,34,\.08\)/, '晕影换成纸面墨色')
  assert.match(forge, /\.stage\{position:absolute;left:444px;right:504px;top:0;bottom:246px\}/, '左右卡片恢复后舞台收回到两栏之间')
  assert.doesNotMatch(forge, /html:not\(\.dark\) \.forge-screen \.stage\{[\s\S]*?--fg:#d8e0ea/, '舞台不再强制深色令牌')
  // 亮色跳过 WebGL、清成纸色，并由 2D 墨线接管星核。
  assert.match(core, /if \(gl && P_STAR && P_HOLE && P_ORB && !paper\)/)
  assert.match(core, /clearColor\(cr, cg, cb, 1\)/)
  assert.match(core, /else if \(!gl \|\| paper\)/)
  assert.match(core, /paper \? 'multiply' : 'lighter'/, '总线与流光在纸面上用相乘')
  assert.doesNotMatch(forge, /\.pl\{/, '星核标注卡样式必须移除')
  assert.doesNotMatch(forge, /\.labels\{/, '星核标注容器样式必须移除')
  assert.match(forge, /--hot:var\(--signal-attention\)/)
  assert.match(forge, /--ok:var\(--signal-live\)/)
})
