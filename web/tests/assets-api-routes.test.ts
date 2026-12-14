// 资产库的全部方法都必须带 /p/<项目> 前缀：库是项目所属的（docs/assets.md），
// 实例面 /api/assets/… 已整体撤掉，任何裸 /api/assets 调用都到不了库。成员、
// 候选、评估、登记、放弃与查询、tree、详情、单位、导出、重建同走项目路由
// （(*Server).Register）。评估一条同时钉住方法：服务端两个面都是 POST
// {id}/evaluate，前端曾经发 PUT（会回 405）。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { api } from '../src/lib/api.ts'

async function requestsWhileOnProject(run: () => Promise<unknown>): Promise<string[]> {
  const originalFetch = globalThis.fetch
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname: '/p/p_example/', search: '', hash: '' } },
  })
  const sent: string[] = []
  globalThis.fetch = async (url, init) => {
    sent.push(`${init?.method ?? 'GET'} ${String(url)}`)
    return new Response('{}', { status: 200 })
  }
  try {
    await run()
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
  return sent
}

test('the project-face asset methods address the project namespace', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await api.assetMembers()
    await api.assetCandidates('pending')
    await api.evaluateAssetCandidate(7, { priority: 1, reason: '覆盖不足', enqueued: false })
    await api.registerAssetCandidate(7, false)
    await api.dropAssetCandidate(7)
  })
  assert.deepEqual(sent, [
    'GET /p/p_example/api/assets/members',
    'GET /p/p_example/api/assets/candidates?status=pending',
    'POST /p/p_example/api/assets/candidates/7/evaluate',
    'POST /p/p_example/api/assets/candidates/7/register',
    'POST /p/p_example/api/assets/candidates/7/drop',
  ])
})

test('the library methods address the project namespace too', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await api.assetSearch('type=="service"')
    await api.assetTree()
    await api.assetDetail(9)
    await api.assetUnits()
    await api.assetUnitCreate('星澜科技')
    await api.assetUnitDelete(1)
    await api.assetUnitAssign(9, 1)
    await api.assetRebuild()
  })
  assert.deepEqual(sent, [
    'GET /p/p_example/api/assets/search?expr=type%3D%3D%22service%22',
    'GET /p/p_example/api/assets/tree',
    'GET /p/p_example/api/assets/9',
    'GET /p/p_example/api/assets/units',
    'POST /p/p_example/api/assets/units',
    'DELETE /p/p_example/api/assets/units/1',
    'POST /p/p_example/api/assets/9/unit',
    'POST /p/p_example/api/assets/rebuild?confirm=assets',
  ])
})

test('the export URL builder stays on the project face', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await fetch(api.assetExportUrl(''))
    await fetch(api.assetExportUrl('type=="service"'))
  })
  assert.deepEqual(sent, [
    'GET /p/p_example/api/assets/export',
    'GET /p/p_example/api/assets/export?expr=type%3D%3D%22service%22',
  ])
})

test('no asset method addresses the removed instance face', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await api.assetMembers()
    await api.assetCandidates('')
    await api.assetSearch('')
    await api.assetTree()
    await api.assetDetail(1)
    await api.assetUnits()
    await api.assetUnitCreate('x')
    await api.assetUnitDelete(1)
    await api.assetUnitAssign(1, 1)
    await api.assetRebuild()
    await fetch(api.assetExportUrl(''))
  })
  for (const line of sent) {
    assert.ok(line.includes('/p/p_example/api/assets'), `instance-face call leaked: ${line}`)
    assert.ok(!/^GET \/api\/assets|^POST \/api\/assets|^DELETE \/api\/assets/.test(line), `instance-face call leaked: ${line}`)
  }
})

// 对抗（review-supervisor-fixes）：URL 形状的边角——无尾斜杠、带 query、
// id 恰为 "p"、地址栏里的编码字符往返。pbase 用 encodeURIComponent 重编码
// projectID 解码后的 id，这些形状都必须原样成立。
test('pbase survives odd but legal location shapes', async () => {
  const shapes: Array<[string, string[]]> = [
    ['/p/p_example', ['GET /p/p_example/api/assets/members']],
    ['/p/p_example/?tab=assets', ['GET /p/p_example/api/assets/members']],
    ['/p/p/', ['GET /p/p/api/assets/members']],
    ['/p/p_%E4%B8%AD/', ['GET /p/p_%E4%B8%AD/api/assets/members']],
  ]
  for (const [pathname, want] of shapes) {
    const sent = await requestsWhileOnProjectWith(pathname, async () => {
      await api.assetMembers()
    })
    assert.deepEqual(sent, want, `pathname ${pathname}`)
  }
})

async function requestsWhileOnProjectWith(pathname: string, run: () => Promise<unknown>): Promise<string[]> {
  const originalFetch = globalThis.fetch
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname, search: '', hash: '' } },
  })
  const sent: string[] = []
  globalThis.fetch = async (url, init) => {
    sent.push(`${init?.method ?? 'GET'} ${String(url)}`)
    return new Response('{}', { status: 200 })
  }
  try {
    await run()
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
  return sent
}
