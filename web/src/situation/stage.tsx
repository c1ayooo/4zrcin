import { useEffect, useRef, useState } from 'react'
import { EmptyState } from '@cyber/ui'
import { actorColor, readStagePalette, STAGE, type StagePalette } from './palette'
import { replayEvents, type BusSlot, type FlowEvent } from './flow'

/**
 * 账本环流舞台。画布只画 flow.ts 的结论：核（四层：虚环/刻度环/证据弧/柔光
 * 内核）、左右两条意图总线（常亮细线 + 标识色方点 + 等宽标签）、以及真实变更
 * 的粒子（拖尾 + 辉光）。没有事件就静止，不造任何运动；prefers-reduced-motion
 * 时不飞粒子，把已回放的变更画成静态弧线高亮。getContext 拿不到（测试环境、
 * 无 2D 上下文的浏览器）时给「画面不可用」，页面的数据面板不受影响。
 */

const PARTICLE_MS = 1600
const TRAIL_SEGMENTS = 14
/** 拖尾占弧线进程的比例（≈80px 量级，随弧长缩放）。 */
const TRAIL_SPAN = 0.25
const MAX_PARTICLES = 80
const FLASH_MS = 120
/** 刻度环上限：超过 240 条事实时按比例合并刻度，不无限画。 */
const TICK_MAX = 240

interface Particle {
  event: FlowEvent
  born: number
}

interface Flash {
  born: number
}

/** 取 2D 上下文；拿不到（无 2D、测试环境、老浏览器）返回 null 而不是抛错。 */
function context2d(canvas: HTMLCanvasElement | null): CanvasRenderingContext2D | null {
  if (!canvas || typeof canvas.getContext !== 'function') return null
  try {
    return canvas.getContext('2d')
  } catch {
    return null
  }
}

/** 画布样式用已解析的颜色；主题切换时重读令牌（UI DESIGN.md §10 的模式）。 */
function useStagePalette(): StagePalette {
  const [palette, setPalette] = useState<StagePalette>(STAGE)
  useEffect(() => {
    if (typeof document === 'undefined' || !document.documentElement || typeof getComputedStyle !== 'function') return
    const root = document.documentElement
    const sync = () => setPalette(readStagePalette(getComputedStyle(root)))
    sync()
    const observer = new MutationObserver(sync)
    observer.observe(root, { attributes: true, attributeFilter: ['class'] })
    return () => observer.disconnect()
  }, [])
  return palette
}

interface SlotPoint extends BusSlot {
  x: number
  y: number
}

interface Geometry {
  w: number
  h: number
  cx: number
  cy: number
  r: number
  left: SlotPoint[]
  right: SlotPoint[]
  extraLeft: number
  extraRight: number
  factsTotal?: number
  factsWithEvidence?: number
}

/** 槽位竖排：按容器高度均分（上下留 30px），超出的由调用方收成 +N。 */
function geometry(
  w: number,
  h: number,
  left: BusSlot[],
  right: BusSlot[],
  extraLeft: number,
  extraRight: number,
): Geometry {
  const r = Math.max(72, Math.min(w, h) * 0.22)
  const pad = 30
  const column = (slots: BusSlot[], x: number): SlotPoint[] => {
    const n = slots.length
    if (n === 0) return []
    const step = (h - pad * 2) / n
    return slots.map((slot, i) => ({ ...slot, x, y: pad + (i + 0.5) * step }))
  }
  return {
    w,
    h,
    cx: w / 2,
    cy: h / 2,
    r,
    left: column(left, 28),
    right: column(right, w - 28),
    extraLeft,
    extraRight,
  }
}

function rimPoint(g: Geometry, x: number, y: number): { x: number; y: number } {
  const dx = g.cx - x
  const dy = g.cy - y
  const len = Math.hypot(dx, dy) || 1
  return { x: g.cx - (dx / len) * (g.r + 6), y: g.cy - (dy / len) * (g.r + 6) }
}

/** 二次贝塞尔：槽位 ↔ 核缘，控制点在连线中垂线外侧，弧向外弯。 */
function arcPoint(g: Geometry, x: number, y: number, t: number): { x: number; y: number } {
  const rim = rimPoint(g, x, y)
  const mx = (rim.x + x) / 2
  const my = (rim.y + y) / 2
  const dx = rim.x - x
  const dy = rim.y - y
  const len = Math.hypot(dx, dy) || 1
  const bend = Math.min(90, len * 0.14)
  const cx = mx - (dy / len) * bend
  const cy = my + (dx / len) * bend
  const u = 1 - t
  return {
    x: u * u * x + 2 * u * t * cx + t * t * rim.x,
    y: u * u * y + 2 * u * t * cy + t * t * rim.y,
  }
}

function ease(t: number): number {
  return t < 0.5 ? 2 * t * t : 1 - (-2 * t + 2) ** 2 / 2
}

function truncate(ctx: CanvasRenderingContext2D, text: string, maxW: number): string {
  if (ctx.measureText(text).width <= maxW) return text
  let t = text
  while (t.length > 1 && ctx.measureText(`${t}…`).width > maxW) t = t.slice(0, -1)
  return `${t}…`
}

function drawScene(
  ctx: CanvasRenderingContext2D,
  g: Geometry,
  palette: StagePalette,
  particles: Particle[],
  flashes: Flash[],
  highlight: Set<string>,
  now: number,
) {
  ctx.clearRect(0, 0, g.w, g.h)
  ctx.fillStyle = palette.background
  ctx.fillRect(0, 0, g.w, g.h)
  ctx.font = '11px "JetBrains Mono", ui-monospace, monospace'
  ctx.textBaseline = 'middle'

  // 粒子飞行中的槽：其常亮细线在这一帧提到 90%，过后随粒子结束回落。
  const active = new Set<string>()
  for (const particle of particles) {
    const age = now - particle.born
    if (age >= 0 && age <= PARTICLE_MS && particle.event.intent !== undefined) {
      active.add(particle.event.intent)
    }
  }

  const drawSide = (slots: SlotPoint[], fromLeft: boolean) => {
    for (const slot of slots) {
      const color = actorColor(palette, slot.actor)
      const startX = fromLeft ? slot.x + 16 : slot.x - 16
      // 常亮细线：这条意图正在运行或待派发——真实的结构。
      ctx.beginPath()
      const steps = 36
      for (let i = 0; i <= steps; i += 1) {
        const p = arcPoint(g, startX, slot.y, i / steps)
        if (i === 0) ctx.moveTo(p.x, p.y)
        else ctx.lineTo(p.x, p.y)
      }
      ctx.strokeStyle = color
      ctx.globalAlpha = active.has(slot.intent) || highlight.has(slot.intent) ? 0.9 : 0.35
      ctx.lineWidth = 1
      ctx.stroke()
      ctx.globalAlpha = 1

      // 槽位：标识色小方点 + 等宽标签（截断到核缘前的空间）。
      ctx.fillStyle = color
      ctx.fillRect(slot.x - 3, slot.y - 3, 6, 6)
      const room = Math.max(40, Math.min(110, (fromLeft ? g.cx - g.r : g.w - (g.cx + g.r)) - slot.x - 26))
      const label = truncate(ctx, slot.title, room)
      ctx.fillStyle = palette.ink2
      if (fromLeft) ctx.fillText(label, slot.x + 12, slot.y + 0.5)
      else ctx.fillText(label, slot.x - 12 - ctx.measureText(label).width, slot.y + 0.5)
    }
  }
  drawSide(g.left, true)
  drawSide(g.right, false)

  // 收拢的 +N（列底）。
  ctx.fillStyle = palette.ink3
  if (g.extraLeft > 0 && g.left.length > 0) ctx.fillText(`+${g.extraLeft}`, g.left[0].x - 6, g.h - 14)
  if (g.extraRight > 0 && g.right.length > 0) ctx.fillText(`+${g.extraRight}`, g.right[0].x - 6, g.h - 14)

  // ---- 账本核：虚环 / 刻度环 / 证据弧 / 柔光内核 ----

  // 最外一圈极淡虚环。
  ctx.beginPath()
  ctx.setLineDash([4, 6])
  ctx.arc(g.cx, g.cy, g.r + 14, 0, Math.PI * 2)
  ctx.strokeStyle = palette.ink3
  ctx.globalAlpha = 0.3
  ctx.lineWidth = 1
  ctx.stroke()
  ctx.setLineDash([])
  ctx.globalAlpha = 1

  // 刻度环：每条事实一个刻度，总数超过 240 时按比例合并。
  const total = g.factsTotal
  if (total !== undefined && total > 0) {
    const step = Math.max(1, Math.ceil(total / TICK_MAX))
    const count = Math.floor(total / step)
    ctx.beginPath()
    for (let k = 0; k < count; k += 1) {
      const angle = -Math.PI / 2 + (k / count) * Math.PI * 2
      const cos = Math.cos(angle)
      const sin = Math.sin(angle)
      ctx.moveTo(g.cx + cos * (g.r - 3), g.cy + sin * (g.r - 3))
      ctx.lineTo(g.cx + cos * (g.r + 3), g.cy + sin * (g.r + 3))
    }
    ctx.strokeStyle = palette.ink3
    ctx.globalAlpha = 0.55
    ctx.lineWidth = 1
    ctx.stroke()
    ctx.globalAlpha = 1

    // 证据弧：with_evidence / total 的比例；比例未知时不画。
    if (typeof g.factsWithEvidence === 'number') {
      const ratio = Math.max(0, Math.min(1, g.factsWithEvidence / total))
      if (ratio > 0) {
        ctx.beginPath()
        ctx.arc(g.cx, g.cy, g.r + 8, -Math.PI / 2, -Math.PI / 2 + ratio * Math.PI * 2)
        ctx.strokeStyle = palette.primary
        ctx.globalAlpha = 0.85
        ctx.lineWidth = 2
        ctx.stroke()
        ctx.globalAlpha = 1
      }
    }
  }

  // 柔光内核：径向渐变（primary → 画布色）+ 边线 + 中心实心点。柔光只存在于画布。
  const glow = ctx.createRadialGradient(g.cx, g.cy, g.r * 0.08, g.cx, g.cy, g.r * 0.95)
  glow.addColorStop(0, palette.primary)
  glow.addColorStop(1, palette.background)
  ctx.globalAlpha = 0.16
  ctx.fillStyle = glow
  ctx.beginPath()
  ctx.arc(g.cx, g.cy, g.r * 0.95, 0, Math.PI * 2)
  ctx.fill()
  ctx.globalAlpha = 1
  ctx.beginPath()
  ctx.arc(g.cx, g.cy, g.r, 0, Math.PI * 2)
  ctx.strokeStyle = palette.hairline
  ctx.lineWidth = 1
  ctx.stroke()
  ctx.beginPath()
  ctx.arc(g.cx, g.cy, 3, 0, Math.PI * 2)
  ctx.fillStyle = palette.primary
  ctx.fill()

  // settle 落核闪光：120ms 单次亮环，不做成持续呼吸。
  for (const flash of flashes) {
    const age = now - flash.born
    if (age < 0 || age > FLASH_MS) continue
    ctx.beginPath()
    ctx.arc(g.cx, g.cy, g.r + 4, 0, Math.PI * 2)
    ctx.strokeStyle = palette.success
    ctx.globalAlpha = 0.9 * (1 - age / FLASH_MS)
    ctx.lineWidth = 2
    ctx.stroke()
    ctx.globalAlpha = 1
  }

  // ---- 粒子：头部 3px 实心 + 渐隐拖尾 + shadowBlur 辉光，沿弧线飞行 ----
  for (const particle of particles) {
    const age = now - particle.born
    if (age < 0 || age > PARTICLE_MS) continue
    const p = ease(age / PARTICLE_MS)
    const event = particle.event
    const slot = [...g.left, ...g.right].find((entry) => entry.intent === event.intent)
    const color = slot
      ? actorColor(palette, slot.actor)
      : event.type === 'settle'
        ? palette.success
        : palette.ink3

    if (!slot) {
      // 无归属：核环涟漪，不编造来源（settle 的意图已离场，同样走涟漪）。
      const radius = event.type === 'outflow'
        ? g.r + ease(p) * 46
        : event.type === 'settle'
          ? g.r + (1 - ease(p)) * 46
          : g.r + 4 + ease(p) * 18
      ctx.beginPath()
      ctx.arc(g.cx, g.cy, radius, 0, Math.PI * 2)
      ctx.strokeStyle = color
      ctx.globalAlpha = Math.max(0, (1 - p) * 0.6)
      ctx.lineWidth = 1.5
      ctx.stroke()
      ctx.globalAlpha = 1
      continue
    }

    const fromLeft = slot.x < g.cx
    const startX = fromLeft ? slot.x + 16 : slot.x - 16
    const fly = (t: number) =>
      event.type === 'outflow' ? arcPoint(g, startX, slot.y, 1 - t) : arcPoint(g, startX, slot.y, t)
    // 拖尾：沿已飞过的弧线回采渐隐点。
    for (let i = TRAIL_SEGMENTS; i >= 1; i -= 1) {
      const t = Math.max(0, p - (i / TRAIL_SEGMENTS) * TRAIL_SPAN)
      const point = fly(t)
      const fade = 1 - i / TRAIL_SEGMENTS
      ctx.beginPath()
      ctx.arc(point.x, point.y, 0.5 + 2.2 * fade, 0, Math.PI * 2)
      ctx.fillStyle = color
      ctx.globalAlpha = 0.65 * fade
      ctx.fill()
      ctx.globalAlpha = 1
    }
    // 头部：3px 实心 + 辉光。
    const head = fly(p)
    ctx.save()
    ctx.shadowColor = color
    ctx.shadowBlur = 10
    ctx.beginPath()
    ctx.arc(head.x, head.y, 3, 0, Math.PI * 2)
    ctx.fillStyle = color
    ctx.fill()
    ctx.restore()
  }
}

interface BusSideProp {
  slots: BusSlot[]
  extra: number
}

export interface FlowStageProps {
  events: FlowEvent[]
  left: BusSideProp
  right: BusSideProp
  /** 刻度环与证据弧的数据来源（board.facts）。缺省时只画核的其余层。 */
  facts?: { total?: number; with_evidence?: number }
}

export function FlowStage({ events, left, right, facts }: FlowStageProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const palette = useStagePalette()
  const [unavailable, setUnavailable] = useState(false)
  // lastSeq 挡住已放过的变更；首帧回放只发生一次。
  const lastSeqRef = useRef(0)
  const replayedRef = useRef(false)
  const particlesRef = useRef<Particle[]>([])
  const flashesRef = useRef<Flash[]>([])
  const highlightRef = useRef<Set<string>>(new Set())
  const rafRef = useRef(0)
  const geoRef = useRef<Geometry | null>(null)

  // 首次挂载时判定 2D 上下文可用性；拿不到就停在「画面不可用」。
  useEffect(() => {
    const ctx = context2d(canvasRef.current)
    if (!ctx || typeof ctx.fillRect !== 'function') setUnavailable(true)
  }, [])

  // 画一帧；有活粒子/闪光才继续跑循环，静止画面只画一次。
  useEffect(() => {
    if (unavailable) return
    const ctx = context2d(canvasRef.current)
    if (!ctx || typeof ctx.fillRect !== 'function') return

    const dpr = typeof devicePixelRatio === 'number' ? devicePixelRatio : 1
    const host = canvasRef.current
    const resize = () => {
      const parent = host?.parentElement
      if (!host || !parent) return
      const w = parent.clientWidth
      const h = parent.clientHeight
      if (w <= 0 || h <= 0) return
      host.width = Math.round(w * dpr)
      host.height = Math.round(h * dpr)
      host.style.width = `${w}px`
      host.style.height = `${h}px`
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      const geo = geometry(w, h, left.slots, right.slots, left.extra, right.extra)
      geo.factsTotal = facts?.total
      geo.factsWithEvidence = facts?.with_evidence
      geoRef.current = geo
      drawScene(ctx, geo, palette, particlesRef.current, flashesRef.current, highlightRef.current, performance.now())
    }
    resize()
    const observer = new ResizeObserver(resize)
    if (host?.parentElement) observer.observe(host.parentElement)
    return () => observer.disconnect()
  }, [unavailable, palette, left, right, facts])

  // 事件到达：首帧回放最近至多 40 条（每 60ms 释放一个），之后按增量释放；
  // reduced-motion 不飞粒子，把已回放的变更画成静态弧线高亮。
  useEffect(() => {
    if (unavailable) return
    const ctx = context2d(canvasRef.current)
    if (!ctx || typeof ctx.fillRect !== 'function') return
    const reduced = typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches
    const now = performance.now()

    if (!replayedRef.current && events.length > 0) {
      replayedRef.current = true
      const batch = replayEvents(events, 40)
      for (const event of batch) lastSeqRef.current = Math.max(lastSeqRef.current, event.seq)
      if (reduced) {
        highlightRef.current = new Set(batch.map((event) => event.intent).filter((id): id is string => id !== undefined))
      } else {
        particlesRef.current = [...particlesRef.current, ...batch.map((event, index) => ({ event, born: now + index * 60 }))]
      }
    } else {
      const fresh = events.filter((event) => event.seq > lastSeqRef.current)
      for (const event of fresh) lastSeqRef.current = Math.max(lastSeqRef.current, event.seq)
      if (reduced) {
        highlightRef.current = new Set(
          replayEvents(events, 40).map((event) => event.intent).filter((id): id is string => id !== undefined),
        )
      } else {
        particlesRef.current = [...particlesRef.current, ...fresh.map((event) => ({ event, born: now }))]
      }
    }
    particlesRef.current = particlesRef.current.slice(-MAX_PARTICLES)

    if (reduced || (particlesRef.current.length === 0 && flashesRef.current.length === 0)) {
      if (reduced) particlesRef.current = []
      if (geoRef.current) {
        drawScene(ctx, geoRef.current, palette, particlesRef.current, flashesRef.current, highlightRef.current, performance.now())
      }
      return
    }
    const frame = () => {
      const tick = performance.now()
      particlesRef.current = particlesRef.current.filter((particle) => {
        if (tick - particle.born <= PARTICLE_MS) return true
        // 完成：粒子落进核心的瞬间核外圈亮一下。
        if (particle.event.type === 'settle') flashesRef.current.push({ born: tick })
        return false
      })
      flashesRef.current = flashesRef.current.filter((flash) => tick - flash.born <= FLASH_MS)
      if (geoRef.current) {
        drawScene(ctx, geoRef.current, palette, particlesRef.current, flashesRef.current, highlightRef.current, tick)
      }
      if (particlesRef.current.length > 0 || flashesRef.current.length > 0) {
        rafRef.current = requestAnimationFrame(frame)
      } else if (geoRef.current) {
        // 粒子放完：回到静止帧。
        drawScene(ctx, geoRef.current, palette, [], [], highlightRef.current, tick)
      }
    }
    cancelAnimationFrame(rafRef.current)
    rafRef.current = requestAnimationFrame(frame)
    return () => cancelAnimationFrame(rafRef.current)
  }, [events, unavailable, palette, left, right, facts])

  // 卸载与页面隐藏都停循环。
  useEffect(() => {
    if (unavailable) return
    const stop = () => {
      cancelAnimationFrame(rafRef.current)
      particlesRef.current = []
      flashesRef.current = []
    }
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') stop()
    }
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      stop()
    }
  }, [unavailable])

  if (unavailable) {
    return (
      <div className="flex h-full items-center justify-center" data-testid="situation-stage-unavailable">
        <EmptyState compact title="画面不可用" description="这台设备的画布初始化失败；计数与账本数据不受影响。" />
      </div>
    )
  }
  return <canvas ref={canvasRef} className="block h-full w-full" data-testid="situation-stage" aria-hidden="true" />
}
