// 工单 08 的接缝：账号链纯函数 + 组件真渲染。
// 纯函数：分组、状态判定、写体构造（点行/上移/停用/新增/编辑/删记录各自的 PUT 请求体）。
// 渲染：RouteList 直接喂文档（不经 Portal、不发请求）；LlmRouteSwitcher 在
// 未托管时渲染为空——单号部署的页头与从前一致；RouteChainCard 覆盖设置卡的
// 链态（只读当前生效行 + 一条记录一张卡）与起始态（新建表单，校验通过才保存）。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import type { LlmRouteView, SettingsView } from '../src/lib/types.ts'
import type { AsyncState } from '../src/lib/hooks.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let RouteList: React.ComponentType<any>
let LlmRouteSwitcher: React.ComponentType<any>
let RouteChainCard: React.ComponentType<any>
let SupplierForm: React.ComponentType<any>
let ConfirmProvider: React.ComponentType<any>
let lib: typeof import('../src/lib/llm-route.ts')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  lib = await server.ssrLoadModule('/src/lib/llm-route.ts')
  const switcher = await server.ssrLoadModule('/src/components/LlmRouteSwitcher.tsx')
  RouteList = switcher.RouteList
  LlmRouteSwitcher = switcher.LlmRouteSwitcher
  const card = await server.ssrLoadModule('/src/components/RouteChainCard.tsx')
  RouteChainCard = card.RouteChainCard
  SupplierForm = card.SupplierForm
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
})

after(async () => {
  await server?.close()
})

// 链：A 家（conn-a）a1/a2，B 家（conn-b）b1；a1 是当前，a2 在冷却。
function view(over: Partial<LlmRouteView> = {}): LlmRouteView {
  const future = new Date(Date.now() + 3600_000).toISOString()
  return {
    connections: [
      { id: 'conn-a', label: 'A 家', base_url: 'https://a.example.com/v1', provider: 'openai', model: 'model-a' },
      { id: 'conn-b', label: 'B 家', base_url: 'https://b.example.com/v1', model: 'model-b' },
    ],
    keys: [
      { id: 'a1', connection_id: 'conn-a', label: 'A1 主号', hint: '····1111' },
      { id: 'a2', connection_id: 'conn-a', label: 'A2', hint: '····2222' },
      { id: 'b1', connection_id: 'conn-b', label: 'B1', hint: '····3333' },
    ],
    run: {
      applied_key: 'a1',
      tracker: { a2: { trips: 1, cooldown_until: future, last_error: 'insufficient_quota' } },
    },
    managed: true,
    current: { key_id: 'a1', label: 'A1 主号', configured: true },
    ...over,
  }
}

test('分组保持链序并按连接聚合', () => {
  const groups = lib.routeGroups(view())
  assert.equal(groups.length, 2)
  assert.equal(groups[0].connection.id, 'conn-a')
  assert.deepEqual(groups[0].rows.map((r: any) => r.key.id), ['a1', 'a2'])
  assert.deepEqual(groups[1].rows.map((r: any) => r.key.id), ['b1'])
})

test('状态判定：当前、冷却带时间、停用', () => {
  const v = view()
  const rows = lib.routeGroups(v).flatMap((g: any) => g.rows)
  assert.equal(rows[0].state, 'current')
  assert.equal(rows[1].state, 'cooldown')
  assert.match(rows[1].cooldownLabel, /^\d{2}:\d{2}$/)
  const disabled = lib.keyRow(view({
    keys: [ { id: 'a1', connection_id: 'conn-a', label: 'A1', hint: '', disabled: true } ],
    current: { key_id: '', configured: false },
  }), { id: 'a1', connection_id: 'conn-a', label: 'A1', hint: '', disabled: true })
  assert.equal(disabled.state, 'disabled')
})

test('点行 = 手动指定：写体带 pinned，secret 全部留空', () => {
  const body = lib.pinBody(view(), 'b1')
  assert.equal(body.pinned, 'b1')
  for (const k of body.keys) assert.equal(k.api_key, undefined)
  assert.equal(body.keys.length, 3)
})

test('上移只交换同连接相邻项，b1 无法越过家界', () => {
  const upB1 = lib.moveKey(view(), 'b1', -1)
  assert.deepEqual(upB1.keys.map((k) => k.id), ['a1', 'a2', 'b1']) // 家界：不动
  const upA2 = lib.moveKey(view(), 'a2', -1)
  assert.deepEqual(upA2.keys.map((k) => k.id), ['a2', 'a1', 'b1'])
})

test('停用当前号会同步清 pinned；恢复不清', () => {
  const off = lib.toggleKey(view(), 'a1', true)
  assert.equal(off.pinned, '')
  const v = view({ pinned: 'b1' })
  assert.equal(lib.toggleKey(v, 'a1', true).pinned, 'b1')
})

test('添加号挂在所属连接的块尾并带上 secret', () => {
  const body = lib.appendKey(view(), { connectionId: 'conn-a', label: 'A3', apiKey: 'sk-new' })
  assert.deepEqual(body.keys.map((k) => k.id), ['a1', 'a2', 'k4', 'b1'])
  const fresh = body.keys.find((k) => k.label === 'A3')
  assert.equal(fresh?.api_key, 'sk-new')
  assert.equal(fresh?.connection_id, 'conn-a')
})

test('恢复自动清 pinned，严格钉住随之失效', () => {
  const v = view({ pinned: 'b1', strict_pin: true })
  const body = lib.autoBody(v)
  assert.equal(body.pinned, '')
  assert.equal(body.strict_pin, false)
})

test('严格钉住写体：只在手动指定下开启，secret 留空', () => {
  const v = view({ pinned: 'b1' })
  const on = lib.strictBody(v, true)
  assert.equal(on.strict_pin, true)
  assert.equal(on.pinned, 'b1')
  for (const k of on.keys) assert.equal(k.api_key, undefined)
  // 关闭
  assert.equal(lib.strictBody(on, false).strict_pin, false)
})

test('RouteList 渲染：分组、当前徽章、冷却徽章、aria-current', async () => {
  const v = view()
  const html = renderToStaticMarkup(
    React.createElement(RouteList, {
      view: v,
      groups: lib.routeGroups(v),
      readonly: false,
      onPin: () => {}, onAuto: () => {}, onMove: () => {}, onToggle: () => {}, onStrict: () => {},
    }),
  )
  assert.match(html, /A 家/)
  assert.match(html, /B 家/)
  assert.match(html, /当前/)
  assert.match(html, /aria-current="true"/)
  assert.match(html, /冷却/)
  assert.match(html, /····1111/)
  assert.ok(!html.includes('sk-'))
})

test('严格钉住开关只在手动指定时出现，开启时显示后果说明', async () => {
  const render = (v: LlmRouteView) =>
    renderToStaticMarkup(
      React.createElement(RouteList, {
        view: v,
        groups: lib.routeGroups(v),
        readonly: false,
        onPin: () => {}, onAuto: () => {}, onMove: () => {}, onToggle: () => {}, onStrict: () => {},
      }),
    )
  assert.ok(!render(view()).includes('严格钉住'))
  const pinned = view({ pinned: 'b1', strict_pin: true })
  const html = render(pinned)
  assert.match(html, /严格钉住/)
  assert.match(html, /不会自动换号/)
})

test('没有账号链时页头入口不渲染', () => {
  const html = renderToStaticMarkup(React.createElement(LlmRouteSwitcher))
  assert.equal(html, '')
})

test('页头入口的出现条件：有链就显示，不看可用号数量', () => {
  assert.equal(lib.hasChain(undefined), false)
  assert.equal(lib.hasChain(null), false)
  assert.equal(lib.hasChain({ keys: [] }), false)
  // 只有一把 Key：显示（面板里能停用、能添加 Key）。
  assert.equal(lib.hasChain(view({ keys: view().keys.slice(0, 1) })), true)
  // 唯一一把被停用：链还在，照样显示。
  assert.equal(lib.hasChain(view({ keys: [{ id: 'a1', connection_id: 'conn-a', label: 'A1', hint: '', disabled: true }] })), true)
  assert.equal(lib.hasChain(view()), true)
})

test('只有一把 Key 时面板：该行是当前、不能手动指定、没有严格钉住区', () => {
  const single = view({ keys: [view().keys[0]] })
  const html = renderToStaticMarkup(
    React.createElement(RouteList, {
      view: single,
      groups: lib.routeGroups(single),
      readonly: false,
      onPin: () => {}, onAuto: () => {}, onMove: () => {}, onToggle: () => {}, onStrict: () => {},
    }),
  )
  assert.match(html, /当前/)
  assert.match(html, /aria-current="true"/)
  // 当前行即手动指定的目标：按钮禁用（disabled=""）。
  assert.match(html, /<button[^>]*disabled=""[^>]*>/)
  assert.ok(!html.includes('严格钉住'))
  assert.ok(!html.includes('恢复自动'))
  // 触发器只显示备注，不带 +N。
  assert.equal(lib.triggerLabel(single), 'A1 主号')
})

// ---- 设置卡（RouteChainCard）的新写体与渲染 ----

// GET /api/settings 的最小形态：家字段全部来自这里。
function settings(over: Partial<SettingsView> = {}): SettingsView {
  return {
    base_url: 'https://gw.example.com/v1',
    api_key_set: true,
    model: 'zrcin-mono',
    provider: 'openai',
    context_window: 200000,
    max_tokens: 8192,
    configured: true,
    path: '/root/.cyber/cyber.yaml',
    ...over,
  } as SettingsView
}

function state<T>(data: T, over: Partial<AsyncState<T>> = {}): AsyncState<T> {
  return {
    data, error: undefined, loading: false, refreshing: false,
    reload() {}, setData() {},
    ...over,
  }
}

// 链为空的最小文档（起始态卡用它）。
function emptyView(): LlmRouteView {
  return { connections: [], keys: [], run: {}, managed: false, current: { configured: false } }
}

test('编辑号：改备注；Key 留空 = 保留（写体不带 api_key），填了才带', () => {
  // 只改备注：api_key 字段整个缺席，服务端保留已存值。
  const relabel = lib.updateKeyBody(view(), 'a2', { label: 'A2 备号' })
  const a2 = relabel.keys.find((k) => k.id === 'a2')
  assert.equal(a2?.label, 'A2 备号')
  assert.equal('api_key' in (a2 ?? {}), false)
  // 换 Key：带上新 secret，且不是回显（读面本就没有 api_key）。
  const withKey = lib.updateKeyBody(view(), 'a2', { label: 'A2', apiKey: ' sk-new-a2 ' })
  const fresh = withKey.keys.find((k) => k.id === 'a2')
  assert.equal(fresh?.api_key, 'sk-new-a2')
  // 其他号原样、pinned/strict_pin 照抄当前态。
  assert.equal(withKey.keys.length, 3)
  assert.equal(withKey.keys.filter((k) => k.id !== 'a2').every((k) => !('api_key' in k)), true)
  assert.equal(withKey.pinned, '')
})

test('编辑家：字段对名下所有号生效（号行不变），其他家不受影响', () => {
  const body = lib.updateConnectionBody(view(), 'conn-a', {
    label: 'A 家改名', baseURL: 'https://a2.example.com/v1', model: 'model-a2', provider: 'anthropic',
    contextWindow: 128000, maxTokens: 4096,
  })
  const a = body.connections.find((c) => c.id === 'conn-a')
  assert.deepEqual(
    { label: a?.label, base_url: a?.base_url, model: a?.model, provider: a?.provider, context_window: a?.context_window, max_tokens: a?.max_tokens },
    { label: 'A 家改名', base_url: 'https://a2.example.com/v1', model: 'model-a2', provider: 'anthropic', context_window: 128000, max_tokens: 4096 },
  )
  // B 家一个字段都没动；keys 数组原样（顺序与归属不变）。
  const b = body.connections.find((c) => c.id === 'conn-b')
  assert.equal(b?.label, 'B 家')
  assert.equal(b?.model, 'model-b')
  assert.deepEqual(body.keys.map((k) => k.id), ['a1', 'a2', 'b1'])
})

test('编辑家：数值缺省 = 不带该字段；协议显式传空串 = 清空', () => {
  const body = lib.updateConnectionBody(view(), 'conn-b', { label: 'B 家', baseURL: 'https://b.example.com/v1', model: 'model-b', provider: '' })
  const b: any = body.connections.find((c) => c.id === 'conn-b')
  assert.equal(b.provider, '')
  assert.equal('context_window' in b, false)
  assert.equal('max_tokens' in b, false)
})

// 复现边界：删除最后一条记录得到空链，服务端校验拒绝（路由至少一个号）——
// 写体本身如实产出空链，错误由服务端 400 回给操作员。
test('删除记录：整家与它的号一起离开写体；pinned 落在别家则保留', () => {
  const body = lib.removeConnection(view({ pinned: 'b1' }), 'conn-b')
  assert.deepEqual(body.connections.map((c) => c.id), ['conn-a'])
  assert.deepEqual(body.keys.map((k) => k.id), ['a1', 'a2'])
  assert.equal(body.pinned, '')
  assert.equal(body.strict_pin, false)
  const keep = lib.removeConnection(view({ pinned: 'a1' }), 'conn-b')
  assert.equal(keep.pinned, 'a1')
})

test('起始态文档：首号继承当前 Key（不带 api_key），家字段取自 settings', () => {
  const v = lib.startView(settings())
  assert.deepEqual(v.keys.map((k) => k.id), ['k1'])
  assert.equal('api_key' in v.keys[0], false) // 服务端让它继承当前生效 Key
  assert.equal(v.keys[0].label, '主号')
  assert.deepEqual(v.connections[0], {
    id: 'conn-1', label: '默认', base_url: 'https://gw.example.com/v1', provider: 'openai',
    model: 'zrcin-mono', context_window: 200000, max_tokens: 8192,
  })
  assert.equal(v.current.configured, true)
})

test('起始态：添加第二个号才生成首个 PUT，且首号仍不带 api_key', () => {
  const draft = lib.startView(settings())
  // 挂到已有家（起始态只有默认家）。
  const existing = lib.appendKey(draft, { connectionId: 'conn-1', label: 'A2', apiKey: 'sk-2' })
  assert.deepEqual(existing.keys.map((k) => k.id), ['k1', 'k2'])
  assert.equal('api_key' in existing.keys[0], false)
  assert.equal(existing.keys[1].api_key, 'sk-2')
  // 新建家：连接与首号一起进写体。
  const fresh = lib.appendConnection(draft, {
    label: 'B 家', baseURL: 'https://b.example.com/v1', provider: '', model: 'model-b',
    contextWindow: 100000, maxTokens: 4096, keyLabel: 'B1', apiKey: 'sk-b1',
  })
  assert.deepEqual(fresh.connections.map((c) => c.id), ['conn-1', 'conn-2'])
  assert.equal(fresh.connections[1].model, 'model-b')
  assert.equal(fresh.keys[0].connection_id, 'conn-1')
  assert.equal('api_key' in fresh.keys[0], false)
  assert.equal(fresh.keys[1].connection_id, 'conn-2')
  assert.equal(fresh.keys[1].api_key, 'sk-b1')
})

test('删除不复用 id：nextKeyID/appendConnection 避开历史上出现过的 id', () => {
  const v = view()
  // 链上 3 个号 → 下一个是 k4；传 avoid（页面上出现过的 id）后跳过已占用的。
  assert.equal(lib.nextKeyID(v), 'k4')
  assert.equal(lib.nextKeyID(v, new Set(['k4', 'k5'])), 'k6')
  const afterAdd = lib.appendKey(v, { connectionId: 'conn-a', label: 'A3', apiKey: 'sk-3' })
  assert.equal(lib.nextKeyID({ ...v, keys: afterAdd.keys }, new Set(['k4'])), 'k5')
  // 连接同理：2 家 → conn-3，avoid 命中后顺延。
  const seen = new Set(['conn-3'])
  const fresh = lib.appendConnection(v, {
    label: 'C 家', baseURL: 'https://c.example.com/v1', provider: '', model: 'model-c',
    keyLabel: 'C1', apiKey: 'sk-c1',
  }, seen)
  assert.equal(fresh.connections[2].id, 'conn-4')
})

test('下移同样只在本家块内：块尾号不动，块内号可以下移', () => {
  const downA1 = lib.moveKey(view(), 'a1', 1)
  assert.deepEqual(downA1.keys.map((k) => k.id), ['a2', 'a1', 'b1'])
  const downA2 = lib.moveKey(view(), 'a2', 1)
  assert.deepEqual(downA2.keys.map((k) => k.id), ['a1', 'a2', 'b1']) // a2 是 A 家块尾：不动
})

test('休眠判定：当前生效连接有地址/模型且对不上链上号', () => {
  assert.equal(lib.offChainCurrent(view()), false)
  assert.equal(lib.offChainCurrent(view({ current: { configured: true, model: 'glm-5.3-flash' } })), true)
  assert.equal(lib.offChainCurrent(view({ current: { configured: true, base_url: 'https://gw.example.com/v1' } })), true)
  assert.equal(lib.offChainCurrent(view({ current: { configured: false } })), false)
})

test('当前生效行文案：链上号 → 备注 · 家 · 模型；不在链上 → 回退 current；未接管', () => {
  assert.equal(lib.currentLine(view()), 'A1 主号 · A 家 · model-a')
  const orphan = view({ current: { key_id: '', label: '外部 Key', model: 'model-x', configured: true } })
  assert.equal(lib.currentLine(orphan), '外部 Key · model-x')
  const bare = view({ current: { key_id: '', configured: false } })
  assert.equal(lib.currentLine(bare), '未接管')
})

// 复现：空实例 GET /api/llm-route 真实返回 {"connections":null,"keys":null}
// （Go nil slice 编码成 null），消费端直接读 keys.length 会整页崩成空白。
// 边界：只归一这两个数组，其余字段（run/managed/current）原样透传。
test('API 读面：空链的 null 数组归一为 []，其余字段原样', async () => {
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const original = globalThis.fetch
  globalThis.fetch = (async () => new Response(JSON.stringify({
    connections: null, keys: null, run: {}, managed: false, current: { configured: false },
  }), { status: 200, headers: { 'Content-Type': 'application/json' } })) as typeof fetch
  try {
    const v = await api.llmRoute()
    assert.deepEqual(v.connections, [])
    assert.deepEqual(v.keys, [])
    assert.deepEqual(v.run, {})
    assert.equal(v.managed, false)
  } finally {
    globalThis.fetch = original
  }
})

// 复现：harness 侧手改了模型连接后路由休眠。之前界面只显示模型名，操作员既
// 看不到这条连接的实际配置，也没有唤醒入口（后端 Readopt 只有首次保存会调用）。
// 边界：只读展示，不改任何路由文档；重新采用才会让链路接管。
test('休眠态设置卡：只读展示当前生效连接的真实配置，并提供「重新采用」', () => {
  const v = view({
    run: { dormant: '当前生效的模型连接不在路由链上；确认后点「重新采用」接管' },
    current: {
      configured: true,
      base_url: 'https://open.bigmodel.cn/api/coding/paas/v4',
      model: 'glm-5.3-flash',
      provider: 'openai',
      key_hint: '····0030',
    },
  })
  const html = renderToStaticMarkup(
    React.createElement(ConfirmProvider, null,
      React.createElement(RouteChainCard, { route: state(v), settings: state(settings()) })),
  )
  assert.match(html, /data-testid="route-offchain-current"/)
  assert.match(html, /当前生效连接不在路由链上/)
  assert.match(html, /https:\/\/open\.bigmodel\.cn\/api\/coding\/paas\/v4/)
  assert.match(html, /glm-5\.3-flash/)
  assert.match(html, /····0030/)
  // 唤醒入口就在休眠提示旁边；文案与服务端原因一致。
  assert.match(html, /重新采用/)
  assert.match(html, /当前生效的模型连接不在路由链上/)
  // 链上号的只读行照旧存在（当前号是 off-chain，故无「当前」徽章）。
  assert.match(html, /A1 主号/)
})

test('重新采用走 POST /api/llm-route/readopt', async () => {
  const { api } = await server.ssrLoadModule('/src/lib/api.ts')
  const original = globalThis.fetch
  let seen: { url: string; method?: string } | null = null
  globalThis.fetch = (async (url: string | URL | Request, init?: RequestInit) => {
    seen = { url: String(url), method: init?.method }
    return new Response(JSON.stringify({ readopt: true }), {
      status: 200, headers: { 'Content-Type': 'application/json' },
    })
  }) as typeof fetch
  try {
    await api.readoptLlmRoute()
  } finally {
    globalThis.fetch = original
  }
  assert.deepEqual(seen, { url: '/api/llm-route/readopt', method: 'POST' })
})

test('设置卡链态渲染：只读当前生效行、一条记录一张卡、徽章与 aria-current', () => {
  const v = view()
  const html = renderToStaticMarkup(
    React.createElement(ConfirmProvider, null,
      React.createElement(RouteChainCard, { route: state(v), settings: state(settings()) })),
  )
  // 顶部只读行（data-testid + 文案），当前号不在页面其他位置可编辑模型字段。
  assert.match(html, /data-testid="route-chain-current"/)
  assert.match(html, /当前生效：/)
  assert.match(html, /A1 主号 · A 家 · model-a/)
  // 每条记录一张卡；带着当前生效号的卡有徽章，字段清单显示模型。
  assert.match(html, /data-testid="route-record"/)
  assert.match(html, /当前生效/)
  assert.match(html, /model-a/)
  // 徽章：当前 / 冷却带时间 / Key 后四位 hint。
  assert.match(html, /当前/)
  assert.match(html, /冷却/)
  assert.match(html, /····2222/)
  assert.match(html, /aria-current="true"/)
  // 行尾操作与底部计数。
  assert.match(html, /编辑 Key A1 主号/)
  assert.match(html, /删除 A1 主号/)
  assert.match(html, /2 家供应商 · 3 个 Key · 3 个可用/)
  assert.ok(!html.includes('sk-'))
})

test('设置卡起始态渲染：新建表单预填当前生效连接，校验通过前不保存', () => {
  const html = renderToStaticMarkup(
    React.createElement(ConfirmProvider, null,
      React.createElement(RouteChainCard, { route: state(emptyView()), settings: state(settings()) })),
  )
  assert.match(html, /data-testid="record-form-create"/)
  // 表单预填：记录名称「默认」，地址与模型取自 settings。
  assert.match(html, /value="默认"/)
  assert.match(html, /https:\/\/gw\.example\.com\/v1/)
  assert.match(html, /value="zrcin-mono"/)
  assert.match(html, /aria-label="API Key"/)
  assert.match(html, /留空则继承当前生效的 Key/)
  assert.match(html, /校验并保存/)
  // 没有任何已保存痕迹。
  assert.ok(!html.includes('当前生效：'))
  assert.match(html, /还没有供应商/)
})

// ---- 「添加供应商」入口、对话框与深链 ----

test('新建供应商的写体：追加链尾，第一个 Key 带 api_key，其余 Key 不带', () => {
  const body = lib.appendConnection(view(), {
    label: 'C 家', baseURL: 'https://c.example.com/v1', provider: 'anthropic', model: 'model-c',
    keyLabel: 'C1', apiKey: 'sk-c1',
  })
  assert.deepEqual(body.connections.map((c) => c.id), ['conn-a', 'conn-b', 'conn-3'])
  assert.deepEqual(body.keys.map((k) => k.id), ['a1', 'a2', 'b1', 'k4'])
  const fresh = body.keys[3]
  assert.equal(fresh.connection_id, 'conn-3')
  assert.equal(fresh.label, 'C1')
  assert.equal(fresh.api_key, 'sk-c1')
  for (const k of body.keys.slice(0, 3)) assert.equal('api_key' in k, false)
  // 手动指定原样带过（换供应商不动当前用哪把）。
  assert.equal(lib.appendConnection(view({ pinned: 'b1' }), {
    label: 'C 家', baseURL: 'https://c.example.com/v1', provider: '', model: 'model-c',
    keyLabel: 'C1', apiKey: 'sk-c1',
  }).pinned, 'b1')
})

test('添加供应商：第一把 Key 必填，留空时不允许提交', () => {
  const props = {
    view: view(), avoid: new Set<string>(), busy: false,
    reload: () => {}, onSaved: () => {}, onCancel: () => {},
  }
  const blank = renderToStaticMarkup(React.createElement(SupplierForm, props))
  assert.match(blank, /第一把 Key/)
  assert.match(blank, /校验并保存/)
  // Key 留空：保存按钮禁用，表单不允许提交（disabled="" 属性，不是类名里的
  // disabled: 变体）。
  assert.match(blank, /disabled=""/)
  const filled = renderToStaticMarkup(
    React.createElement(SupplierForm, { ...props, initial: { apiKey: 'sk-c1' } }),
  )
  assert.ok(!filled.includes('disabled=""')) // Key 就位：取消与保存都可点
})

test('链上已有 Key：设置卡出现「添加供应商」入口；起始态不出现', () => {
  const chainHtml = renderToStaticMarkup(
    React.createElement(ConfirmProvider, null,
      React.createElement(RouteChainCard, { route: state(view()), settings: state(settings()) })),
  )
  assert.match(chainHtml, /LLM 供应商/)
  assert.match(chainHtml, /添加供应商/)
  const emptyHtml = renderToStaticMarkup(
    React.createElement(ConfirmProvider, null,
      React.createElement(RouteChainCard, { route: state(emptyView()), settings: state(settings()) })),
  )
  assert.ok(!emptyHtml.includes('添加供应商')) // 起始态保留预填表单，没有这个入口
})

test('深链 add=supplier：解析是纯函数，只认 supplier', () => {
  assert.equal(lib.wantsAddSupplier('?view=settings&tab=model&add=supplier'), true)
  assert.equal(lib.wantsAddSupplier('?add=supplier&tab=model'), true)
  assert.equal(lib.wantsAddSupplier('?tab=model'), false)
  assert.equal(lib.wantsAddSupplier('?add=key'), false)
  assert.equal(lib.wantsAddSupplier(''), false)
})

