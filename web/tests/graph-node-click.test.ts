// 图谱画布的点击-拖拽分界（复现测试）。
//
// 修复前的行为：按住节点后的**任何** pointermove——哪怕鼠标点击自带的 1px 抖动——
// 都把 moved 置真并按拖拽处理。后果是点击永不生效：节点被抖动带走（layered 布局
// 还会 holdAt 把它钉在新位置上，「点击会漂移」），释放时走拖拽分支不触发 onSelect。
//
// 契约（与平移路径同一 slop）：
//   - 按压后位移 ≤ 2px（NODE_DRAG_SLOP_PX）：仍是点击——节点不动，释放时选中；
//   - 位移超出 slop：是拖拽——节点跟随指针，释放不选中（放置语义不变）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

const original = {
  window: Object.getOwnPropertyDescriptor(globalThis, 'window'),
  document: Object.getOwnPropertyDescriptor(globalThis, 'document'),
  raf: Object.getOwnPropertyDescriptor(globalThis, 'requestAnimationFrame'),
  caf: Object.getOwnPropertyDescriptor(globalThis, 'cancelAnimationFrame'),
}

let server: Awaited<ReturnType<typeof createTestServer>>
let GraphCanvas: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

// 单节点模型：节点画在 (0,0)，画布相机缺省是 {0,0,1}（无 DOM 时 syncSize 量不到
// 尺寸，openingCamera 落空），所以 client (0,0) 的指针必然落在节点上。
const model = {
  nodes: [
    {
      id: 's:in_1',
      type: 'step',
      label: '验证边界',
      status: 'running',
      x: 0,
      y: 0,
      vx: 0,
      vy: 0,
      degree: 1,
      w: 60,
      h: 20,
      depth: 1,
    },
  ],
  edges: [],
  byId: new Map(),
  edgesById: new Map(),
} as any
model.byId.set('s:in_1', model.nodes[0])

function installHostStubs() {
  const media = {
    matches: false,
    media: '',
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      devicePixelRatio: 2,
      innerWidth: 1440,
      innerHeight: 900,
      matchMedia: () => media,
      addEventListener() {},
      removeEventListener() {},
      localStorage: { getItem: () => null, setItem() {}, removeItem() {} },
      location: { protocol: 'http:', host: '127.0.0.1:1' },
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      visibilityState: 'visible',
      addEventListener() {},
      removeEventListener() {},
    },
  })
  Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: () => 0 })
  Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: () => {} })
}

function restoreHostStubs() {
  for (const [key, descriptor] of Object.entries(original)) {
    const name = key === 'raf' ? 'requestAnimationFrame' : key === 'caf' ? 'cancelAnimationFrame' : key
    if (descriptor) Object.defineProperty(globalThis, name, descriptor)
    else Reflect.deleteProperty(globalThis, name)
  }
}

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  GraphCanvas = (await server.ssrLoadModule('/src/components/GraphCanvas.tsx')).GraphCanvas
  installHostStubs()
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

after(async () => {
  restoreHostStubs()
  await server?.close()
})

function canvasProps(): any {
  const node = renderer!.root.findAll((candidate) => candidate.type === ('canvas' as any))[0]
  assert.ok(node, 'the canvas is rendered')
  return node!.props
}

/** 一套可以驱动 pointer handler 的假 currentTarget。 */
function pointerTarget() {
  return { setPointerCapture() {}, focus() {}, releasePointerCapture() {} }
}

/** 在画布上模拟一次按压-移动-释放手势，收集 onSelect 的结果。 */
async function gesture(points: Array<[number, number]>, selected: string | null = null) {
  const picks: Array<string | null> = []
  await act(async () => {
    renderer = create(
      React.createElement(GraphCanvas, {
        model,
        selected,
        matches: null,
        showLabels: false,
        layout: 'layered',
        onSelect: (id: string | null) => picks.push(id),
      }),
    )
  })
  const props = canvasProps()
  const target = pointerTarget()
  const [down, ...moves] = points
  props.onPointerDown({
    pointerId: 1,
    pointerType: 'mouse',
    button: 0,
    clientX: down[0],
    clientY: down[1],
    currentTarget: target,
  })
  for (const [x, y] of moves) {
    props.onPointerMove({ pointerId: 1, pointerType: 'mouse', clientX: x, clientY: y, currentTarget: target })
  }
  const last = points[points.length - 1]
  props.onPointerUp({ pointerId: 1, pointerType: 'mouse', clientX: last[0], clientY: last[1], currentTarget: target })
  return picks
}

test('点击自带的 1px 抖动不算拖拽：节点不动，释放时选中', async () => {
  // 按下 (0,0)，指针在按下位置 1px 内抖动两次后释放——修复前这条手势走拖拽
  // 分支：不选中，节点还被挪到 (1,1) 并被 layered 布局钉住。
  const picks = await gesture([[0, 0], [1, 0], [1, 1], [1, 1]])
  assert.deepEqual(picks, ['s:in_1'], 'a jittered click must still select the node')
})

test('位移超过 2px 才是拖拽：节点跟随指针，释放不选中', async () => {
  const picks = await gesture([[0, 0], [40, 0], [40, 0]])
  assert.deepEqual(picks, [], 'a real drag must not select on release')
})

test('抖动内的点击在已选中节点上仍然收起（切换语义保持）', async () => {
  const picks = await gesture([[0, 0], [0, 1], [0, 1]], 's:in_1')
  assert.deepEqual(picks, [null], 'a jittered click on the selected node must collapse it')
})
