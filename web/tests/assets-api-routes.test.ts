// 项目面的资产接口必须带 /p/<项目> 前缀。成员、候选、评估、登记、放弃五条只挂
// 在项目路由上（(*Server).Register）；裸 /api/assets/… 会落到实例面的资产库
// 分支，被当成资产 id 解析而回 400——项目里的证据页因此整个不可用。实例库的
// tree/detail/rebuild 相反只挂在实例面。复现的是组合副本交叉评审的甲-3a：单线
// 的 Go 测试直调处理函数、前端测试替换了 api 对象，两边都看不到这个前缀。
// 评估一条同时钉住方法：服务端两个面都是 POST {id}/evaluate，前端曾经发 PUT
// （会回 405）——界面上还没有调用方，所以同样是单线看不见的错。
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

test('the instance library methods stay on the instance face', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await api.assetLibraryTree('')
    await api.assetLibraryDetail(9)
  })
  assert.deepEqual(sent, ['GET /api/assets/tree', 'GET /api/assets/9'])
})

// 单位归属与 CSTX 导出是库级操作，只挂实例面；项目页只读（行上带单位徽标，
// 筛选走查询语言），不存在项目面的单位路由可混用。
test('unit and export methods stay on the instance face', async () => {
  const sent = await requestsWhileOnProject(async () => {
    await api.assetUnits()
    await api.assetUnitCreate('星澜科技')
    await api.assetUnitDelete(1)
    await api.assetUnitAssign(9, 1)
  })
  assert.deepEqual(sent, [
    'GET /api/assets/units',
    'POST /api/assets/units',
    'DELETE /api/assets/units/1',
    'POST /api/assets/9/unit',
  ])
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
