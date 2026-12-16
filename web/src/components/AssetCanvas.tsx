import { useEffect, useMemo, useRef, useState } from 'react'
import { useGraphPalette } from '@/graph/use-palette'
import { layoutAssetGraph, type AssetGraphNode, type AssetResolution } from '@/lib/asset-graph'
import type { AssetGroup } from '@/lib/types'

// 资产关系画布：节点是 pill 卡（类型色描边 + 覆盖状态点），实线=从属、虚线=
// 解析到（子域名 record_value → IP）。布局来自 lib/asset-graph 的确定性纯
// 函数，同一份输入必得同一份坐标；相机只提供平移/缩放/复位。画布只承载结构
// ——端口、URL、服务名这些数据行在侧栏清单里，不压成色点。
//
// 取色走 useGraphPalette（token → 画布色的唯一合法姿势，UI DESIGN.md §10）；
// 本文件不写任何 hex/rgb 字面量。

/** 类型 → 调色板字段的映射；图例的 DOM 色块走 ASSET_TYPE_LEGEND 的 token。 */
const TYPE_COLOR_FIELD: Record<string, 'primary' | 'info' | 'success' | 'warning' | 'ai' | 'ink3'> = {
  root_domain: 'primary',
  subdomain: 'primary',
  ip: 'info',
  service: 'success',
  endpoint: 'warning',
  app: 'ai',
}

/** 图例（页面渲染）：与画布的 TYPE_COLOR_FIELD 同源同序。 */
export const ASSET_TYPE_LEGEND: ReadonlyArray<{ type: string; label: string; token: string }> = [
  { type: 'root_domain', label: '域名', token: 'var(--primary)' },
  { type: 'ip', label: 'IP', token: 'var(--info)' },
  { type: 'service', label: '服务', token: 'var(--success)' },
  { type: 'endpoint', label: '端点', token: 'var(--warning)' },
  { type: 'app', label: '应用', token: 'var(--ai)' },
]

interface Camera {
  x: number
  y: number
  k: number
}

interface Box {
  x0: number
  y0: number
  x1: number
  y1: number
}

/**
 * 相机钳位：视口（世界坐标）必须盖住内容盒 + 40 余量——左缘不越过盒左-40、
 * 右缘不早于盒右+40。注意世界与屏幕的换算：viewportLeft = -cam.x/k，
 * viewportRight = (w - cam.x)/k，两个约束分别给出 cam.x 的下限与上限；
 * 放大过头（视口装不下盒+余量）时取区间中点，保住一侧。
 */
function clampCam(cam: Camera, w: number, h: number, box: Box): Camera {
  if (w <= 0 || h <= 0) return cam
  const k = Math.min(2.5, Math.max(0.3, cam.k))
  const minX = -k * (box.x0 - 40)
  const maxX = w - k * (box.x1 + 40)
  const minY = -k * (box.y0 - 40)
  const maxY = h - k * (box.y1 + 40)
  const clamp1 = (v: number, lo: number, hi: number) => (lo > hi ? (lo + hi) / 2 : Math.min(hi, Math.max(lo, v)))
  return {
    k,
    x: clamp1(cam.x, minX, maxX),
    y: clamp1(cam.y, minY, maxY),
  }
}

function layoutBox(nodes: AssetGraphNode[], fallback: Box): Box {
  if (nodes.length === 0) return fallback
  // 只从节点自身取包围盒：与默认盒做并集会把远角也算进内容，fit 就歪了。
  let x0 = Infinity
  let y0 = Infinity
  let x1 = -Infinity
  let y1 = -Infinity
  for (const n of nodes) {
    x0 = Math.min(x0, n.x - 40)
    y0 = Math.min(y0, n.y - 30)
    x1 = Math.max(x1, n.x + 40)
    y1 = Math.max(y1, n.y + 30)
  }
  return { x0, y0, x1, y1 }
}

function fitCam(w: number, h: number, box: Box): Camera {
  const cx = (box.x0 + box.x1) / 2
  const cy = (box.y0 + box.y1) / 2
  const k = Math.min(2, Math.max(0.3, Math.min(w / (box.x1 - box.x0 + 60), h / (box.y1 - box.y0 + 60))))
  return clampCam({ x: w / 2 - cx * k, y: h / 2 - cy * k, k }, w, h, box)
}

function nodeWidth(label: string): number {
  return Math.min(220, Math.max(64, 24 + label.length * 7))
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

function truncateText(ctx: CanvasRenderingContext2D, text: string, maxWidth: number): string {
  if (ctx.measureText(text).width <= maxWidth) return text
  let cut = text.length
  while (cut > 1 && ctx.measureText(text.slice(0, cut) + '…').width > maxWidth) cut -= 1
  return text.slice(0, cut) + '…'
}

export function AssetCanvas({ groups, resolutions, selectedID, onOpen }: {
  groups: AssetGroup[]
  resolutions: AssetResolution[]
  selectedID: number | null
  onOpen: (id: number) => void
}) {
  const palette = useGraphPalette()
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const [size, setSize] = useState({ w: 0, h: 0 })
  const [cam, setCam] = useState<Camera>({ x: 0, y: 0, k: 1 })
  const [hovered, setHovered] = useState<number | null>(null)
  const dragRef = useRef<{ px: number; py: number; cx: number; cy: number } | null>(null)
  // 用户一旦手动移动过相机就不再自动 fit：数据到达/过滤变化引起的布局变化
  // 只在用户没接过相机时才重新收进来，避免抹掉操作员的视角。
  const movedRef = useRef(false)

  const layout = useMemo(() => {
    if (size.w === 0 || size.h === 0) return null
    return layoutAssetGraph(groups, { width: size.w, height: size.h, resolutions })
  }, [groups, resolutions, size.w, size.h])

  const box = useMemo(
    () => layoutBox(layout?.nodes ?? [], { x0: -80, y0: -80, x1: 80, y1: 80 }),
    [layout],
  )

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

  // 有尺寸且布局就绪时收进内容包围盒；用户动过相机（拖拽/缩放）后不再自动
  // fit，复位键随时回到 fit。
  useEffect(() => {
    if (size.w > 0 && size.h > 0 && !movedRef.current && layout && layout.nodes.length > 0) {
      setCam(fitCam(size.w, size.h, box))
    }
  }, [size, box, layout])

  // 滚轮缩放必须用非被动监听：React 的 onWheel 是 passive 的，preventDefault
  // 无效，浏览器会把滚轮继续交给页面处理。
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    const onWheel = (e: WheelEvent) => {
      e.preventDefault()
      movedRef.current = true
      const rect = canvas.getBoundingClientRect()
      const mx = e.clientX - rect.left
      const my = e.clientY - rect.top
      setCam(cam => {
        const factor = e.deltaY < 0 ? 1.1 : 0.9
        const k = Math.min(2.5, Math.max(0.3, cam.k * factor))
        return clampCam({ k, x: mx - ((mx - cam.x) * k) / cam.k, y: my - ((my - cam.y) * k) / cam.k }, size.w, size.h, box)
      })
    }
    canvas.addEventListener('wheel', onWheel, { passive: false })
    return () => canvas.removeEventListener('wheel', onWheel)
  }, [size, box])

  const hitNode = useMemo(() => {
    if (!layout) return null
    return (mx: number, my: number): AssetGraphNode | null => {
      const wx = (mx - cam.x) / cam.k
      const wy = (my - cam.y) / cam.k
      for (const n of layout.nodes) {
        const w = nodeWidth(n.label)
        const h = n.root ? 30 : 26
        if (wx >= n.x - w / 2 && wx <= n.x + w / 2 && wy >= n.y - h / 2 && wy <= n.y + h / 2) return n
      }
      return null
    }
  }, [layout, cam])

  // 绘制。
  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas || !layout || typeof canvas.getContext !== 'function' || size.w === 0 || size.h === 0) return
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    const dpr = typeof window !== 'undefined' && window.devicePixelRatio ? window.devicePixelRatio : 1
    canvas.width = Math.round(size.w * dpr)
    canvas.height = Math.round(size.h * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    // 底色 + 点阵：与图谱页同一层背景，空视野可辨认，不是一整块深色。
    ctx.fillStyle = palette.colors.background
    ctx.fillRect(0, 0, size.w, size.h)
    ctx.save()
    ctx.fillStyle = palette.dots
    const step = 24
    const ox = ((cam.x % step) + step) % step
    const oy = ((cam.y % step) + step) % step
    for (let x = ox; x < size.w; x += step) {
      for (let y = oy; y < size.h; y += step) {
        ctx.fillRect(x, y, 1.5, 1.5)
      }
    }
    ctx.restore()

    ctx.save()
    ctx.translate(cam.x, cam.y)
    ctx.scale(cam.k, cam.k)
    const byId = new Map(layout.nodes.map(n => [n.id, n]))

    // 从属边：实线 hairline；解析边：虚线 info——它是这次重构要补的那层关系。
    const drawEdge = (edge: { source: number; target: number }, dashed: boolean) => {
      const a = byId.get(edge.source)
      const b = byId.get(edge.target)
      if (!a || !b) return
      const touch = hovered !== null && (edge.source === hovered || edge.target === hovered)
      ctx.beginPath()
      ctx.moveTo(a.x, a.y)
      ctx.lineTo(b.x, b.y)
      ctx.strokeStyle = touch ? palette.colors.primary : dashed ? palette.colors.info : palette.divider
      ctx.lineWidth = touch ? 1.6 : dashed ? 1 : 1.2
      ctx.setLineDash(dashed ? [5, 4] : [])
      ctx.stroke()
      ctx.setLineDash([])
    }
    for (const edge of layout.edges) drawEdge(edge, false)
    for (const edge of layout.resolutionEdges) drawEdge(edge, true)

    for (const n of layout.nodes) {
      const w = nodeWidth(n.label)
      const h = n.root ? 30 : 26
      const color = palette.colors[TYPE_COLOR_FIELD[n.type] ?? 'ink3']
      const active = selectedID === n.id || hovered === n.id
      roundRectPath(ctx, n.x - w / 2, n.y - h / 2, w, h, 9)
      ctx.fillStyle = palette.colors.surface
      ctx.fill()
      ctx.strokeStyle = active ? palette.colors.primary : color
      ctx.lineWidth = active ? 2 : n.root ? 1.5 : 1.1
      ctx.stroke()
      ctx.textAlign = 'center'
      ctx.font = '500 11px "JetBrains Mono","Cascadia Code",monospace'
      ctx.fillStyle = n.root ? palette.colors.ink : palette.colors.ink2
      ctx.fillText(truncateText(ctx, n.label, w - 12), n.x, n.y + 4)
      // 覆盖状态点：只有服务端给出的 tested/untested 才画，范围外不着色。
      if (n.coverage === 'tested' || n.coverage === 'untested') {
        ctx.beginPath()
        ctx.arc(n.x + w / 2 - 8, n.y - h / 2 + 8, 3.5, 0, Math.PI * 2)
        ctx.fillStyle = n.coverage === 'tested' ? palette.colors.success : palette.colors.warning
        ctx.fill()
      }
    }
    ctx.restore()
  }, [layout, palette, cam, size, hovered, selectedID])

  return (
    <div ref={wrapRef} className="relative h-[420px] w-full overflow-hidden rounded-xl border border-hairline" data-testid="asset-canvas">
      <button
        type="button"
        data-testid="asset-canvas-reset"
        aria-label="复位视角"
        title="复位视角"
        className="absolute right-2 top-2 z-10 rounded-md border border-hairline bg-surface-2/80 px-2 py-0.5 text-meta text-ink-2 hover:text-ink"
        onClick={() => setCam(fitCam(size.w, size.h, box))}
      >
        复位
      </button>
      {layout && layout.nodes.length === 0 && (
        <p className="pointer-events-none absolute inset-0 flex items-center justify-center text-caption text-ink-3">
          还没有可摆的资产
        </p>
      )}
      <canvas
        ref={canvasRef}
        className={`h-full w-full ${hovered !== null ? 'cursor-pointer' : 'cursor-grab active:cursor-grabbing'}`}
        onPointerDown={e => {
          dragRef.current = { px: e.clientX, py: e.clientY, cx: cam.x, cy: cam.y }
          e.currentTarget.setPointerCapture(e.pointerId)
        }}
        onPointerMove={e => {
          const rect = e.currentTarget.getBoundingClientRect()
          const mx = e.clientX - rect.left
          const my = e.clientY - rect.top
          const d = dragRef.current
          if (d) {
            const moved = Math.abs(e.clientX - d.px) + Math.abs(e.clientY - d.py)
            setCam(cam => clampCam({ ...cam, x: d.cx + (e.clientX - d.px), y: d.cy + (e.clientY - d.py) }, size.w, size.h, box))
            if (moved > 4) {
              movedRef.current = true
              setHovered(null)
            }
            return
          }
          const hit = hitNode?.(mx, my) ?? null
          setHovered(hit ? hit.id : null)
        }}
        onPointerUp={e => {
          const d = dragRef.current
          dragRef.current = null
          if (!d) return
          // 没有拖动位移才算点击：拖完松手不该顺带打开详情。
          if (Math.abs(e.clientX - d.px) + Math.abs(e.clientY - d.py) > 4) return
          const rect = e.currentTarget.getBoundingClientRect()
          const hit = hitNode?.(e.clientX - rect.left, e.clientY - rect.top) ?? null
          if (hit) onOpen(hit.id)
        }}
        onPointerLeave={() => { dragRef.current = null; setHovered(null) }}
      />
    </div>
  )
}
