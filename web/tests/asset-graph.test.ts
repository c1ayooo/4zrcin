// 资产图谱布局、解析对应与类型分布的复现测试。
//
// 失败原因：资产从证据 tab 升为独立页后，图谱区第一次渲染依赖一份确定性布局——
//   - 同一批资产两次布局必须得到同一坐标，否则深链定位与截图不可复现；
//   - 每个根/子资产恰好一个节点，每条从属恰好一条边；
//   - 解析对应（子域名 record_value → IP）是第二类边：单独返回，不在前端
//     重判关系——缺解析记录就不连，不从名字推断、不按父链猜；
//   - 类型分布按真实分组计数，不合并未知类型、不丢子节点。
// 边界：空库、单根无子、含未知类型、无解析记录都覆盖。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { assetCorrespondence, assetRowMeta, assetTypeDistribution, layoutAssetGraph, overviewAssetComposition } from '../src/lib/asset-graph.ts'
import type { AssetGroup } from '../src/lib/types.ts'

function member(id: number, type: string, label = `a${id}`, attrs?: Record<string, unknown>) {
  return {
    id, type, label, key: label, parent_id: 0, attrs,
    first_seen: '2026-01-01T00:00:00Z', last_seen: '2026-01-01T00:00:00Z',
  }
}

function group(id: number, type: string, children: ReturnType<typeof member>[] = []): AssetGroup {
  return { asset: member(id, type), children }
}

test('空库布局没有节点也没有边', () => {
  const layout = layoutAssetGraph([])
  assert.equal(layout.nodes.length, 0)
  assert.equal(layout.edges.length, 0)
})

test('根与子各一个节点，每条从属一条边', () => {
  const layout = layoutAssetGraph([
    group(1, 'root_domain', [member(2, 'subdomain'), member(3, 'ip')]),
    group(4, 'root_domain'),
  ])
  assert.equal(layout.nodes.length, 4)
  assert.equal(layout.edges.length, 2)
  assert.deepEqual(layout.edges, [{ source: 1, target: 2 }, { source: 1, target: 3 }])
  assert.equal(layout.nodes.filter((n) => n.root).length, 2)
})

test('同一输入两次布局坐标完全一致（可复现）', () => {
  const groups = [group(1, 'root_domain', [member(2, 'service'), member(3, 'endpoint')]), group(4, 'ip', [member(5, 'app')])]
  const a = layoutAssetGraph(groups, { width: 900, height: 600 })
  const b = layoutAssetGraph(groups, { width: 900, height: 600 })
  assert.deepEqual(
    a.nodes.map((n) => [n.id, n.x, n.y]),
    b.nodes.map((n) => [n.id, n.x, n.y]),
  )
})

test('解析对应：record_value 点到 IP 成员就连一条，缺记录或对不上就不连', () => {
  const groups: AssetGroup[] = [
    { asset: member(1, 'root_domain', 'example.com'), children: [
      member(2, 'subdomain', 'app.example.com', { record_value: ['10.0.0.5', '10.9.9.9'] }),
      member(3, 'ip', '10.0.0.5'),
    ] },
    { asset: member(4, 'ip', '10.0.0.7'), children: [] },
    { asset: member(5, 'subdomain', 'bare.example.com'), children: [] },
  ]
  const res = assetCorrespondence(groups)
  // 只连真实存在的解析：10.0.0.5 命中成员 3；10.9.9.9 不在库里不编造；
  // bare 没有解析记录不连。
  assert.deepEqual(res, [{ subdomainID: 2, ipID: 3 }])
})

test('解析对应按 key 与 label 双路匹配，大小写与空白不敏感', () => {
  const groups: AssetGroup[] = [
    { asset: member(1, 'root_domain', 'example.com'), children: [member(2, 'subdomain', 'a.example.com', { record_value: [' 2001:DB8::1 '] })] },
    { asset: member(3, 'ip', '2001:db8::1'), children: [] },
  ]
  assert.deepEqual(assetCorrespondence(groups), [{ subdomainID: 2, ipID: 3 }])
})

test('布局带解析边：单独返回、参与收敛但保持确定性', () => {
  const groups: AssetGroup[] = [
    { asset: member(1, 'root_domain', 'example.com'), children: [member(2, 'subdomain', 'app.example.com', { record_value: ['10.0.0.5'] })] },
    { asset: member(3, 'ip', '10.0.0.5'), children: [] },
  ]
  const resolutions = assetCorrespondence(groups)
  const a = layoutAssetGraph(groups, { width: 800, height: 600, resolutions })
  const b = layoutAssetGraph(groups, { width: 800, height: 600, resolutions })
  assert.deepEqual(a.resolutionEdges, [{ source: 2, target: 3 }])
  assert.deepEqual(a.nodes.map((n) => [n.id, n.x, n.y]), b.nodes.map((n) => [n.id, n.x, n.y]))
  // 从属边不混入解析边：2 的从属是根 1，解析是 3。
  assert.deepEqual(a.edges, [{ source: 1, target: 2 }])
  // 解析对的两端不在节点集里时跳过（护栏，正常调用方给不出这种输入）。
  const stray = layoutAssetGraph(groups, { width: 800, height: 600, resolutions: [{ subdomainID: 2, ipID: 999 }] })
  assert.deepEqual(stray.resolutionEdges, [])
})

test('布局坐标落在画布内', () => {
  const layout = layoutAssetGraph([group(1, 'root_domain', [member(2, 'ip')])], { width: 400, height: 300 })
  for (const n of layout.nodes) {
    assert.ok(n.x >= 16 && n.x <= 384, `x=${n.x} 越界`)
    assert.ok(n.y >= 16 && n.y <= 284, `y=${n.y} 越界`)
  }
})

test('类型分布按真实分组计数，含根节点与未知类型', () => {
  const dist = assetTypeDistribution([
    group(1, 'root_domain', [member(2, 'ip'), member(3, 'ip')]),
    group(4, 'root_domain', [member(5, 'weird_type')]),
  ])
  const byType = new Map(dist.map((d) => [d.type, d.count]))
  assert.equal(byType.get('root_domain'), 2)
  assert.equal(byType.get('ip'), 2)
  assert.equal(byType.get('weird_type'), 1)
  assert.equal(dist.reduce((s, d) => s + d.count, 0), 5)
})

// 失败原因：项目概览的资产构成若直接复用来源类型分布，service 会单列成第四类，
// 操作员要的「接口地址」就少了服务；域名也会被 root_domain/subdomain 拆成两行。
test('概览资产构成合并域名与接口地址，service 计入接口地址', () => {
  const composition = overviewAssetComposition([
    group(1, 'root_domain', [
      member(2, 'subdomain'),
      member(3, 'ip'),
      member(4, 'service'),
      member(5, 'endpoint'),
      member(6, 'app'),
      member(7, 'weird_type'),
    ]),
  ])
  assert.deepEqual(composition, [
    { label: 'IP', count: 1 },
    { label: '域名', count: 2 },
    { label: '接口地址', count: 2 },
  ])
  assert.deepEqual(overviewAssetComposition([]), [
    { label: 'IP', count: 0 },
    { label: '域名', count: 0 },
    { label: '接口地址', count: 0 },
  ])
})

// 失败原因：清单行若直接列 label，服务只显示一个 host:port，端口和 URL 无从
// 读起；若前端自己拼 URL，又会把 attrs 里没有的字段编出来。边界：服务/端点
// 才读 url，未知类型不给任何派生摘要（不冒名、不编空话）。
test('清单行按 attrs 派生摘要：服务=名字·端口、端点=方法 路径、未知类型为空', () => {
  const groups: AssetGroup[] = [{
    asset: member(1, 'root_domain', 'example.com'),
    children: [
      { ...member(2, 'subdomain', 'a.example.com'), attrs: { record_type: 'A' } },
      { ...member(3, 'ip', '10.0.0.9') },
      { ...member(4, 'service', 'example.com:443'), attrs: { service_name: 'HTTPS', service_type: 'http', port: 443, url: 'https://example.com' } },
      { ...member(6, 'endpoint', 'GET /api'), attrs: { method: 'GET', path: '/api', url: 'https://example.com' } },
      { ...member(7, 'weird_type', 'mystery') },
    ],
  }]
  const [sub, ip, service, endpoint, mystery] = groups[0].children.map(assetRowMeta)
  assert.deepEqual(sub, { meta: 'A' })
  assert.deepEqual(ip, {})
  assert.deepEqual(service, { meta: 'HTTPS · 443', url: 'https://example.com' })
  assert.deepEqual(endpoint, { meta: 'GET /api', url: 'https://example.com' })
  assert.deepEqual(mystery, {})
})
