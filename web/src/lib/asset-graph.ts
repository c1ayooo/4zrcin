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
  /** 从属边：同一根资产下的父子，从 assets_view 的分组直接来。 */
  edges: AssetGraphEdge[]
  /** 解析边：子域名 record_value → IP，与从属边分开返回、分开渲染。 */
  resolutionEdges: AssetGraphEdge[]
}

const TYPE_ORDER: Record<string, number> = {
  root_domain: 0, subdomain: 1, ip: 2, service: 3, endpoint: 4, app: 5,
}

/** 节点 pill 的画布宽度：与 AssetCanvas 的渲染宽度同一条公式，布局据此留距。 */
function pillWidth(label: string): number {
  return Math.min(220, Math.max(64, 24 + label.length * 7))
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
 * resolutions 是解析对应（子域名→IP）：作为第二类弱弹簧参与收敛，单独返回，
 * 不与从属边混在一份输出里。两端不在节点集里的解析对跳过——同一份 groups
 * 推出来的 id 必然在集里，这条护栏只为调用方手拼输入时保住确定性。
 */
export function layoutAssetGraph(
  groups: AssetGroup[],
  opts: { width: number; height: number; iterations?: number; seed?: number; resolutions?: AssetResolution[] } = { width: 800, height: 600 },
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

  const rootRadius = Math.min(w, h) * 0.42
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
      const jitter = (next(seed) - 0.5) * rootRadius * 1.2
      nodes.push({
        id: child.id, label: child.label, type: child.type,
        coverage: child.coverage, root: false,
        x: rx + jitter, y: ry + jitter, vx: 0, vy: 0,
      })
      edges.push({ source: group.asset.id, target: child.id })
    })
  })

  const byID = new Map(nodes.map((n) => [n.id, n]))
  const resolutionEdges: AssetGraphEdge[] = []
  for (const r of opts.resolutions ?? []) {
    if (byID.has(r.subdomainID) && byID.has(r.ipID)) {
      resolutionEdges.push({ source: r.subdomainID, target: r.ipID })
    }
  }

  const repulsion = Math.max(w, h) / (nodes.length + 4) * 8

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
    // 弹簧：同一根资产下的子节点向根收拢，目标距离按两枚 pill 的宽度算——
    // 固定距离会让宽标签叠在一起；解析边更弱，它表达的是「指向同一台机器」，
    // 不改变从属层级的主次。
    const springs: Array<{ edge: AssetGraphEdge; factor: number }> = edges.map((edge) => ({ edge, factor: 0.02 }))
    for (const edge of resolutionEdges) springs.push({ edge, factor: 0.008 })
    for (const { edge, factor } of springs) {
      const s = byID.get(edge.source)!
      const t = byID.get(edge.target)!
      const dx = t.x - s.x
      const dy = t.y - s.y
      const d = Math.max(Math.sqrt(dx * dx + dy * dy), 1)
      const rest = (pillWidth(s.label) + pillWidth(t.label)) / 2 + 30
      const f = (d - rest) * factor
      const fx = (dx / d) * f
      const fy = (dy / d) * f
      s.vx += fx; s.vy += fy
      t.vx -= fx; t.vy -= fy
    }
    // 阻尼收敛；边界钳位防漂出。没有向心力：弹簧把结构锚在根上，居中交给
    // 相机的 fit——向心会把整张图压回画布中心，pill 全叠在一起。
    for (const n of nodes) {
      n.vx *= 0.82
      n.vy *= 0.82
      n.x = Math.max(16, Math.min(w - 16, n.x + n.vx))
      n.y = Math.max(16, Math.min(h - 16, n.y + n.vy))
    }
  }
  return { nodes, edges, resolutionEdges }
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

/** 清单行派生 meta 的一行：只展示 attrs 里真实存在的字段，缺项不补空话。 */
export interface AssetRowMeta {
  meta?: string
  url?: string
}

function attrValue(value: unknown): string | undefined {
  if (typeof value === 'string') return value || undefined
  if (typeof value === 'number' && Number.isFinite(value)) return String(value)
  return undefined
}

function attrString(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined
}

/** 清单行的类型化摘要：服务=名字·端口、端点=方法 路径、子域名=记录类型、应用=包名。 */
export function assetRowMeta(member: AssetMember): AssetRowMeta {
  const a = member.attrs ?? {}
  if (member.type === 'service') {
    const name = attrValue(a.service_name) ?? (a.service_type === 'http' ? 'HTTP 服务' : '服务')
    const port = attrValue(a.port)
    return { meta: port ? `${name} · ${port}` : name, url: attrValue(a.url) }
  }
  if (member.type === 'endpoint') {
    return { meta: [attrString(a.method), attrValue(a.path)].filter(Boolean).join(' '), url: attrValue(a.url) }
  }
  if (member.type === 'subdomain') return { meta: attrValue(a.record_type) }
  if (member.type === 'app') return { meta: attrValue(a.bundle_id) }
  return {}
}

/** 一条解析对应：子域名 → 它的解析记录点名的 IP 成员。 */
export interface AssetResolution {
  subdomainID: number
  ipID: number
}

function trimAddr(value: string): string {
  return value.trim().toLowerCase()
}

/**
 * 域名 ↔ IP 的解析对应：只读服务端 attrs——子域名的 `record_value`（解析记录）
 * 与 IP 成员的 key/label 精确匹配。没有解析记录就不连：前端不重判关系，
 * 不从名字推断、不按父链猜。
 */
export function assetCorrespondence(groups: AssetGroup[]): AssetResolution[] {
  const ips = new Map<string, number>()
  const collect = (m: AssetMember) => {
    if (m.type !== 'ip') return
    ips.set(trimAddr(m.key), m.id)
    ips.set(trimAddr(m.label), m.id)
  }
  for (const g of groups) {
    collect(g.asset)
    for (const c of g.children) collect(c)
  }
  const out: AssetResolution[] = []
  for (const g of groups) {
    for (const c of [...g.children, g.asset]) {
      if (c.type !== 'subdomain') continue
      const raw = c.attrs?.record_value
      if (!Array.isArray(raw)) continue
      for (const value of raw) {
        if (typeof value !== 'string') continue
        const ipID = ips.get(trimAddr(value))
        if (ipID !== undefined && ipID !== c.id) out.push({ subdomainID: c.id, ipID })
      }
    }
  }
  return out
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
