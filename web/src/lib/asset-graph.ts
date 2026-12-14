import type { AssetCoverageState, AssetGroup, AssetMember } from './types.ts'

/**
 * 资产关系图谱的前端布局：把「根资产 + 下级」的分组树摊成一张力导向图。
 *
 * 判定说明：布局和配色是展示层，来源类型、覆盖态都由服务端给出，这里只做
 * 几何与分组——不重新推导覆盖状态，也不把图谱里的连线当成事实关系（连线只
 * 表达「同一根资产下的从属」这一层已落账的结构）。同一份输入必须得到同一份
 * 坐标（种子化的初始角度），这样 URL 深链指向某个资产时位置稳定、截图可复现。
 */

export interface AssetGraphNode {
  id: number
  label: string
  type: string
  coverage?: AssetMember['coverage']
  root: boolean
  x: number
  y: number
  vx: number
  vy: number
}

export interface AssetGraphEdge {
  source: number
  target: number
}

export interface AssetGraphLayout {
  nodes: AssetGraphNode[]
  edges: AssetGraphEdge[]
}

const TYPE_ORDER: Record<string, number> = {
  root_domain: 0, subdomain: 1, ip: 2, service: 3, endpoint: 4, app: 5,
}

type Seed = { value: number }
function next(seed: Seed): number {
  // xorshift32，固定种子 → 每次布局同一坐标，避免抖动与截图漂移。
  let x = seed.value
  x ^= x << 13
  x ^= x >>> 17
  x ^= x << 5
  seed.value = x >>> 0
  return seed.value / 0xffffffff
}

/**
 * 纯几何布局：根节点成环铺开，子节点挂在根周围，再跑若干步斥力/弹簧收敛。
 * 节点上限由调用方给的 groups 决定（页面截断到 500），seeded 保证可复现。
 */
export function layoutAssetGraph(
  groups: AssetGroup[],
  opts: { width: number; height: number; iterations?: number; seed?: number } = { width: 800, height: 600 },
): AssetGraphLayout {
  const iterations = opts.iterations ?? 180
  const seed: Seed = { value: opts.seed ?? 0x9e3779b9 }
  const w = Math.max(opts.width, 1)
  const h = Math.max(opts.height, 1)
  const cx = w / 2
  const cy = h / 2

  const roots = [...groups].sort((a, b) => {
    const ta = TYPE_ORDER[a.asset.type] ?? 99
    const tb = TYPE_ORDER[b.asset.type] ?? 99
    return ta - tb || a.asset.id - b.asset.id
  })
  const nodes: AssetGraphNode[] = []
  const edges: AssetGraphEdge[] = []

  const rootRadius = Math.min(w, h) * 0.28
  roots.forEach((group, gi) => {
    const angle = roots.length === 1 ? 0 : (gi / roots.length) * Math.PI * 2
    const rx = cx + Math.cos(angle) * rootRadius
    const ry = cy + Math.sin(angle) * rootRadius
    nodes.push({
      id: group.asset.id, label: group.asset.label, type: group.asset.type,
      coverage: group.asset.coverage, root: true,
      x: rx, y: ry, vx: 0, vy: 0,
    })
    group.children.forEach((child) => {
      const jitter = (next(seed) - 0.5) * rootRadius * 0.9
      nodes.push({
        id: child.id, label: child.label, type: child.type,
        coverage: child.coverage, root: false,
        x: rx + jitter, y: ry + jitter, vx: 0, vy: 0,
      })
      edges.push({ source: group.asset.id, target: child.id })
    })
  })

  const byID = new Map(nodes.map((n) => [n.id, n]))
  const repulsion = Math.max(w, h) / (nodes.length + 4) * 3
  const spring = Math.min(w, h) * 0.09

  for (let step = 0; step < iterations; step++) {
    // 斥力：所有节点两两排斥，密集区自然散开。
    for (let i = 0; i < nodes.length; i++) {
      for (let j = i + 1; j < nodes.length; j++) {
        const a = nodes[i]
        const b = nodes[j]
        let dx = a.x - b.x
        let dy = a.y - b.y
        let d2 = dx * dx + dy * dy
        if (d2 < 1) { dx = next(seed) - 0.5; dy = next(seed) - 0.5; d2 = 1 }
        const d = Math.sqrt(d2)
        const f = repulsion / d2
        const fx = (dx / d) * f
        const fy = (dy / d) * f
        a.vx += fx; a.vy += fy
        b.vx -= fx; b.vy -= fy
      }
    }
    // 弹簧：同一根资产下的子节点向根收拢。
    for (const edge of edges) {
      const s = byID.get(edge.source)!
      const t = byID.get(edge.target)!
      const dx = t.x - s.x
      const dy = t.y - s.y
      const d = Math.max(Math.sqrt(dx * dx + dy * dy), 1)
      const f = (d - spring) * 0.02
      const fx = (dx / d) * f
      const fy = (dy / d) * f
      s.vx += fx; s.vy += fy
      t.vx -= fx; t.vy -= fy
    }
    // 向心 + 阻尼，避免整体漂出画布。
    for (const n of nodes) {
      n.vx += (cx - n.x) * 0.004
      n.vy += (cy - n.y) * 0.004
      n.vx *= 0.82
      n.vy *= 0.82
      n.x = Math.max(16, Math.min(w - 16, n.x + n.vx))
      n.y = Math.max(16, Math.min(h - 16, n.y + n.vy))
    }
  }
  return { nodes, edges }
}

export interface AssetTypeSlice {
  type: string
  count: number
}

/** 来源类型分布：只数已知类型，未知类型各自的键原样保留，不合并成「其它」。 */
export function assetTypeDistribution(groups: AssetGroup[]): AssetTypeSlice[] {
  const counts = new Map<string, number>()
  for (const group of groups) {
    counts.set(group.asset.type, (counts.get(group.asset.type) ?? 0) + 1)
    for (const child of group.children) {
      counts.set(child.type, (counts.get(child.type) ?? 0) + 1)
    }
  }
  return [...counts.entries()]
    .map(([type, count]) => ({ type, count }))
    .sort((a, b) => b.count - a.count || a.type.localeCompare(b.type))
}

/** 卡片里的一行派生资产：只展示 attrs 里真实存在的字段，缺项不补空话。 */
export interface AssetCardRow {
  id: number
  label: string
  type: string
  meta?: string
  url?: string
  coverage?: AssetCoverageState
}

export interface AssetCardSection {
  key: string
  label: string
  rows: AssetCardRow[]
}

export interface AssetCard {
  root: AssetMember
  children: number
  services: number
  ports: number
  urls: number
  sections: AssetCardSection[]
}

const CARD_SECTIONS: readonly { key: string; label: string; types: readonly string[] }[] = [
  { key: 'subdomain', label: '子域名', types: ['subdomain'] },
  { key: 'ip', label: 'IP', types: ['ip'] },
  { key: 'service', label: '服务', types: ['service'] },
  { key: 'endpoint', label: '端点 / URL', types: ['endpoint'] },
  { key: 'app', label: '应用', types: ['app'] },
]

function attrValue(value: unknown): string | undefined {
  if (typeof value === 'string') return value || undefined
  if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  return undefined
}

function cardRow(member: AssetMember): AssetCardRow {
  const a = member.attrs ?? {}
  let meta: string | undefined
  let url: string | undefined
  if (member.type === 'service') {
    const name = attrValue(a.service_name) ?? (a.service_type === 'http' ? 'HTTP 服务' : '服务')
    const port = attrValue(a.port)
    meta = port ? `${name} · ${port}` : name
    url = attrValue(a.url)
  } else if (member.type === 'endpoint') {
    meta = [attrString(a.method), attrValue(a.path)].filter(Boolean).join(' ')
    url = attrValue(a.url)
  } else if (member.type === 'subdomain') {
    meta = attrValue(a.record_type)
  } else if (member.type === 'app') {
    meta = attrValue(a.bundle_id)
  }
  return { id: member.id, label: member.label, type: member.type, meta, url, coverage: member.coverage }
}

function attrString(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined
}

/** 按根资产拆卡：服务、端口、URL 都从成员自带的 attrs 读，不在前端重判关系。 */
export function assetCards(groups: AssetGroup[]): AssetCard[] {
  return groups.map((group) => {
    const ports = new Set<string>()
    const urls = new Set<string>()
    for (const child of group.children) {
      const a = child.attrs ?? {}
      const port = attrValue(a.port)
      if (child.type === 'service' && port) ports.add(port)
      const url = attrValue(a.url)
      if ((child.type === 'service' || child.type === 'endpoint') && url) urls.add(url)
    }
    const sections = CARD_SECTIONS
      .map((section) => ({
        key: section.key,
        label: section.label,
        rows: group.children
          .filter((child) => section.types.includes(child.type))
          .map(cardRow),
      }))
      .filter((section) => section.rows.length > 0)
    // 未知类型不冒名、不丢行：原样保留在最后一段。
    const known = new Set(CARD_SECTIONS.flatMap((s) => [...s.types]))
    const other = group.children.filter((child) => !known.has(child.type)).map(cardRow)
    if (other.length) sections.push({ key: 'other', label: '其它', rows: other })
    return {
      root: group.asset,
      children: group.children.length,
      services: group.children.filter((child) => child.type === 'service').length,
      ports: ports.size,
      urls: urls.size,
      sections,
    }
  })
}

export interface OverviewAssetSlice {
  label: string
  count: number
}

// 项目概览只按操作员关心的三类读资产：service 与 endpoint 同属接口地址，
// root_domain 与 subdomain 同属域名；app 与未知类型不冒充这三类。
const OVERVIEW_ASSET_TYPES = [
  { label: 'IP', types: ['ip'] },
  { label: '域名', types: ['root_domain', 'subdomain'] },
  { label: '接口地址', types: ['endpoint', 'service'] },
] as const

/** 概览资产构成：固定三类、固定顺序，零资产也显示三行，避免切换项目时布局跳动。 */
export function overviewAssetComposition(groups: AssetGroup[]): OverviewAssetSlice[] {
  const counts = new Map(assetTypeDistribution(groups).map(({ type, count }) => [type, count]))
  return OVERVIEW_ASSET_TYPES.map(({ label, types }) => ({
    label,
    count: types.reduce((sum, type) => sum + (counts.get(type) ?? 0), 0),
  }))
}
