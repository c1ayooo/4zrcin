import { useEffect, useMemo, useRef, useState } from 'react'
import { useGraphPalette } from '@/graph/use-palette'
import type { PierForwardView, PierNodeView, PierRelayView } from '@/lib/types'

// 隧道拓扑画布：控制面 → 引擎 → 中继 → 发布端口 → 节点 的固定链路，用图谱页的
// 视觉语言渲染（同一份画布调色板、pill 卡片、hairline 边）。链路是确定的，所以
// 布局固定；相机只提供平移与缩放。类型用颜色区分，状态（在线/可达）用状态点。

export type TunnelNodeKind = 'control' | 'engine' | 'relay' | 'port' | 'node'

export const TUNNEL_TYPES: Record<TunnelNodeKind, { label: string; token: string }> = {
  control: { label: '控制面', token: 'var(--primary)' },
  engine: { label: '隧道引擎', token: 'var(--ai)' },
  relay: { label: '中继', token: 'var(--warning)' },
  port: { label: '发布端口', token: 'var(--info)' },
  node: { label: '已部署节点', token: 'var(--success)' },
}

interface TunnelCard {
  id: string
  kind: TunnelNodeKind
  title: string
  sub?: string
  x: number
  y: number
  w: number
  h: number
  color: string
  dot?: string
}

interface TunnelLink {
  from: string
  to: string
  label?: string
  dashed?: boolean
  color?: string
}

function hexRatio(): number {
  return typeof window !== 'undefined' && window.devicePixelRatio ? window.devicePixelRatio : 1
}

function buildCards(relay: PierRelayView, forwards: PierForwardView[], nodes: PierNodeView[], palette: ReturnType<typeof useGraphPalette>): TunnelCard[] {
  const cards: TunnelCard[] = [
    { id: 'control', kind: 'control', title: '控制面', sub: '本机', x: 90, y: 130, w: 104, h: 36, color: palette.colors.primary, dot: palette.colors.success },
    { id: 'engine', kind: 'engine', title: '隧道引擎', sub: '4zrouter', x: 280, y: 130, w: 108, h: 36, color: palette.colors.ai },
    { id: 'relay', kind: 'relay', title: '中继', sub: relay.addr, x: 470, y: 130, w: 168, h: 36, color: palette.colors.warning },
  ]
  const hub = forwards.find(f => f.publish_port === relay.hub_port)
  const web = forwards.find(f => f.publish_port === relay.console_port)
  cards.push({
    id: 'port-hub', kind: 'port', title: `Hub :${relay.hub_port}`, sub: hub ? hub.local : '未发布',
    x: 700, y: 74, w: 196, h: 38, color: palette.colors.info,
    dot: hub ? (hub.reachable === true ? palette.colors.success : hub.reachable === false ? palette.colors.warning : palette.colors.ink3) : palette.colors.ink3,
  })
  cards.push({
    id: 'port-console', kind: 'port', title: `控制台 :${relay.console_port}`, sub: web ? web.local : '未发布',
    x: 700, y: 190, w: 196, h: 38, color: palette.colors.info,
    dot: web ? (web.reachable === true ? palette.colors.success : web.reachable === false ? palette.colors.warning : palette.colors.ink3) : palette.colors.ink3,
  })
  const shown = nodes.slice(0, 3)
  shown.forEach((node, i) => {
    const y = [62, 130, 198][i] ?? 130
    cards.push({
      id: `node-${node.id}`, kind: 'node', title: node.name, sub: node.online ? '在线' : '离线',
      x: 900, y, w: 104, h: 36,
      color: node.online ? palette.colors.success : palette.colors.stopped,
      dot: node.online ? palette.colors.success : palette.colors.stopped,
    })
  })
  return cards
}

function roundRectPath(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number): void {
  ctx.beginPath()
  ctx.moveTo(x + r, y)
  ctx.arcTo(x + w, y, x + w, y + h, r)
  ctx.arcTo(x + w, y + h, x, y + h, r)
  ctx.arcTo(x, y + h, x, y, r)
  ctx.arcTo(x, y, x + w, y, r)
  ctx.closePath()
}

export function TunnelCanvas({ relay, forwards, nodes, alive }: {
  relay: PierRelayView
  forwards: PierForwardView[]
  nodes: PierNodeView[]
  alive: boolean
}) {
  const palette = useGraphPalette()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  const [cam, setCam] = useState({ x: 0, y: 0, k: 1 })
  const dragRef = useRef<{ px: number; py: number; cx: number; cy: number } | null>(null)

  const cards = useMemo(() => buildCards(relay, forwards, nodes, palette), [relay, forwards, nodes, palette])
  const links = useMemo<TunnelLink[]>(() => {
    const out: TunnelLink[] = [
      { from: 'control', to: 'engine', label: '子进程' },
      { from: 'engine', to: 'relay', label: 'socks5 反向', color: alive ? palette.colors.success : palette.colors.warning },
      { from: 'relay', to: 'port-hub' },
      { from: 'relay', to: 'port-console' },
      { from: 'port-hub', to: 'control', label: '转发回本机', dashed: true },
      { from: 'port-console', to: 'control', dashed: true },
    ]
    for (const n of nodes.slice(0, 3)) out.push({ from: `node-${n.id}`, to: 'relay', label: '拨号' })
    return out
  }, [nodes, alive, palette])

  // 尺寸跟随容器。
  useEffect(() => {
    const el = wrapRef.current
    if (!el || typeof ResizeObserver !== 'function') return
    const ro = new ResizeObserver(entries => {
      const r = entries[0]?.contentRect
      if (r) setSize({ w: r.width, h: r.height })
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  // 首次有尺寸时把链路居中。
  useEffect(() => {
    if (size.w > 0 && size.h > 0) {
      setCam(cam => (cam.x === 0 && cam.y === 0 && cam.k === 1 ? { x: size.w / 2 - 520, y: size.h / 2 - 130, k: 1 } : cam))
    }
  }, [size])

  // 绘制。
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || typeof canvas.getContext !== 'function' || size.w === 0 || size.h === 0) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    const dpr = hexRatio()
    canvas.width = Math.round(size.w * dpr)
    canvas.height = Math.round(size.h * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.fillStyle = palette.colors.background
    ctx.fillRect(0, 0, size.w, size.h)

    ctx.save()
    ctx.translate(cam.x, cam.y)
    ctx.scale(cam.k, cam.k)
    const byId = new Map(cards.map(c => [c.id, c]))

    // 边：hairline 的半透明线，虚线表示"转发回本机"的反向语义。
    for (const link of links) {
      const a = byId.get(link.from)
      const b = byId.get(link.to)
      if (!a || !b) continue
      ctx.beginPath()
      ctx.moveTo(a.x + a.w / 2, a.y)
      ctx.lineTo(b.x + b.w / 2, b.y)
      ctx.strokeStyle = link.color ?? palette.colors.hairline
      ctx.lineWidth = link.dashed ? 1 : 1.5
      ctx.setLineDash(link.dashed ? [5, 4] : [])
      ctx.stroke()
      ctx.setLineDash([])
      if (link.label) {
        ctx.font = '11px "JetBrains Mono","Cascadia Code",monospace'
        ctx.fillStyle = palette.colors.ink3
        const mx = (a.x + a.w / 2 + b.x + b.w / 2) / 2
        const my = (a.y + b.y) / 2 - 6
        ctx.textAlign = 'center'
        ctx.fillText(link.label, mx, my)
      }
    }

    // 卡片：surface 底、类型色描边、标题 + mono 副行、右上角状态点。
    for (const c of cards) {
      roundRectPath(ctx, c.x - c.w / 2, c.y - c.h / 2, c.w, c.h, 9)
      ctx.fillStyle = palette.colors.surface
      ctx.fill()
      ctx.strokeStyle = c.color
      ctx.lineWidth = 1.5
      ctx.stroke()
      ctx.textAlign = 'center'
      ctx.font = '600 12px "Inter","PingFang SC","Microsoft YaHei",sans-serif'
      ctx.fillStyle = palette.colors.ink
      if (c.sub) {
        ctx.fillText(c.title, c.x, c.y - 2)
        ctx.font = '11px "JetBrains Mono","Cascadia Code",monospace'
        ctx.fillStyle = palette.colors.ink3
        const sub = c.sub.length > 24 ? c.sub.slice(0, 23) + '…' : c.sub
        ctx.fillText(sub, c.x, c.y + 12)
      } else {
        ctx.fillText(c.title, c.x, c.y + 4)
      }
      if (c.dot) {
        ctx.beginPath()
        ctx.arc(c.x + c.w / 2 - 8, c.y - c.h / 2 + 8, 3.5, 0, Math.PI * 2)
        ctx.fillStyle = c.dot
        ctx.fill()
      }
    }
    ctx.restore()
  }, [cards, links, palette, cam, size])

  return (
    <div ref={wrapRef} className="relative h-64 w-full overflow-hidden rounded-lg border border-hairline" data-testid="tunnel-canvas">
      <canvas
        ref={canvasRef}
        className="h-full w-full cursor-grab active:cursor-grabbing"
        onPointerDown={e => {
          dragRef.current = { px: e.clientX, py: e.clientY, cx: cam.x, cy: cam.y }
          e.currentTarget.setPointerCapture(e.pointerId)
        }}
        onPointerMove={e => {
          const d = dragRef.current
          if (d) setCam(cam => ({ ...cam, x: d.cx + (e.clientX - d.px), y: d.cy + (e.clientY - d.py) }))
        }}
        onPointerUp={() => { dragRef.current = null }}
        onWheel={e => {
          e.preventDefault()
          const factor = e.deltaY < 0 ? 1.1 : 0.9
          setCam(cam => {
            const k = Math.min(3, Math.max(0.5, cam.k * factor))
            const rect = e.currentTarget.getBoundingClientRect()
            const mx = e.clientX - rect.left
            const my = e.clientY - rect.top
            return { k, x: mx - ((mx - cam.x) * k) / cam.k, y: my - ((my - cam.y) * k) / cam.k }
          })
        }}
      />
      <div className="pointer-events-none absolute bottom-2 left-2 flex flex-wrap items-center gap-2 rounded-md bg-surface-2/80 px-2 py-1" data-testid="tunnel-legend">
        {Object.entries(TUNNEL_TYPES).map(([kind, t]) => (
          <span key={kind} className="inline-flex items-center gap-1 text-meta text-ink-2">
            <span className="inline-block h-2 w-2 rounded-sm" style={{ background: t.token }} />
            {t.label}
          </span>
        ))}
      </div>
    </div>
  )
}
