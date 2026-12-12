// 资产图谱布局与类型分布的复现测试。
//
// 失败原因：资产从证据 tab 升为独立页后，图谱区第一次渲染依赖一份确定性布局——
//   - 同一批资产两次布局必须得到同一坐标，否则深链定位与截图不可复现；
//   - 每个根/子资产恰好一个节点，每条从属恰好一条边；
//   - 类型分布按真实分组计数，不合并未知类型、不丢子节点。
// 边界：空库、单根无子、含未知类型都覆盖。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { assetTypeDistribution, layoutAssetGraph, overviewAssetComposition } from '../src/lib/asset-graph.ts'
import type { AssetGroup } from '../src/lib/types.ts'

function member(id: number, type: string, label = `a${id}`) {
  return {
    id, type, label, key: label, parent_id: 0,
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
