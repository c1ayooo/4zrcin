// Ambient particle field for the map. It is a decorative canvas, not a second
// graph surface: no data, no hit testing, no focus stop, no accessible name.
// The map canvas keeps every pointer/keyboard event; this layer only borrows
// the big screen's quiet deep-space texture and reads its colours from the
// same graph palette so theme changes stay in one place.
import { useEffect, useRef } from 'react'
import type { GraphPalette } from '@/graph/palette'

type Mote = {
  x: number
  y: number
  vx: number
  vy: number
  size: number
  tone: 0 | 1 | 2 | 3
  phase: number
  drift: number
}

/** Deterministic layout: screenshots and reduced-motion frames stay stable. */
function makeMote(width: number, height: number, index: number): Mote {
  const angle = ((index * 137.508) * Math.PI) / 180
  const speed = 0.06 + ((index * 17) % 11) * 0.018
  const tone = index % 8 === 0 ? 1 : index % 5 === 0 ? 2 : index % 3 === 0 ? 3 : 0
  return {
    x: (((index * 73) % 1000) / 1000) * width,
    y: (((index * 191) % 1000) / 1000) * height,
    vx: Math.cos(angle) * speed,
    vy: Math.sin(angle) * speed * 0.55,
    size: 0.6 + ((index * 29) % 13) / 10,
    tone: tone as Mote['tone'],
    phase: (((index * 47) % 1000) / 1000) * Math.PI * 2,
    drift: 0.6 + ((index * 13) % 7) / 10,
  }
}

function toneColor(palette: GraphPalette, tone: Mote['tone']): string {
  if (tone === 1) return palette.colors.success
  if (tone === 2) return palette.colors.warning
  if (tone === 3) return palette.colors.ink3
  return palette.colors.primary
}

export function GraphFx({ palette }: { palette: GraphPalette }) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)

  useEffect(() => {
    const canvas = canvasRef.current
    const stage = canvas?.parentElement
    if (!canvas || !stage || typeof canvas.getContext !== 'function') return
    const ctx = canvas.getContext('2d')
    if (!ctx) return

    let width = 1
    let height = 1
    let motes: Mote[] = []
    let raf = 0
    let last = 0
    let onScreen = true
    let pageVisible = typeof document === 'undefined' || document.visibilityState !== 'hidden'
    const motionQuery = typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-reduced-motion: reduce)')
      : undefined
    let reduced = motionQuery?.matches ?? false

    const draw = (elapsed: number) => {
      ctx.clearRect(0, 0, width, height)

      // Three faint signal threads. They borrow the big screen's sweep without
      // drawing a second core: low alpha, no nodes, no zone marking.
      ctx.save()
      ctx.lineWidth = 1
      for (let index = 0; index < 3; index += 1) {
        const y = height * (0.24 + index * 0.26)
        const shift = reduced ? 0 : (elapsed * (0.008 + index * 0.002)) % Math.max(width, 1)
        const gradient = ctx.createLinearGradient(shift - 80, y, shift + width + 80, y - height * 0.1)
        gradient.addColorStop(0, 'transparent')
        gradient.addColorStop(0.5, palette.colors.primary)
        gradient.addColorStop(1, 'transparent')
        ctx.strokeStyle = gradient
        ctx.globalAlpha = 0.055
        ctx.beginPath()
        ctx.moveTo(-80, y + 24)
        ctx.bezierCurveTo(width * 0.3, y - 34, width * 0.7, y + 42, width + 80, y - 24)
        ctx.stroke()
      }
      ctx.restore()

      for (const mote of motes) {
        const wobble = reduced ? 0 : Math.sin(elapsed * 0.00035 * mote.drift + mote.phase) * 4
        const bob = reduced ? 0 : Math.cos(elapsed * 0.00028 * mote.drift + mote.phase) * 3
        ctx.fillStyle = toneColor(palette, mote.tone)
        ctx.globalAlpha = mote.tone === 0 ? 0.32 : 0.18
        ctx.beginPath()
        ctx.arc(mote.x + wobble, mote.y + bob, mote.size, 0, Math.PI * 2)
        ctx.fill()
        if (mote.tone === 0 && mote.size > 1.4) {
          ctx.globalAlpha = 0.07
          ctx.beginPath()
          ctx.arc(mote.x + wobble, mote.y + bob, mote.size * 3, 0, Math.PI * 2)
          ctx.fill()
        }
      }
      ctx.globalAlpha = 1
    }

    const frame = (now: number) => {
      if (!reduced && onScreen && pageVisible) {
        const delta = Math.min(48, last ? now - last : 16)
        last = now
        const step = delta / 16
        for (const mote of motes) {
          mote.x += mote.vx * step
          mote.y += mote.vy * step
          if (mote.x < -8) mote.x = width + 8
          else if (mote.x > width + 8) mote.x = -8
          if (mote.y < -8) mote.y = height + 8
          else if (mote.y > height + 8) mote.y = -8
        }
        draw(now)
        raf = requestAnimationFrame(frame)
        return
      }
      raf = 0
      last = 0
      draw(0)
    }

    const syncLoop = () => {
      if (raf) cancelAnimationFrame(raf)
      raf = 0
      last = 0
      if (reduced || !onScreen || !pageVisible) {
        draw(0)
        return
      }
      raf = requestAnimationFrame(frame)
    }

    const resize = () => {
      const rect = stage.getBoundingClientRect()
      width = Math.max(1, Math.floor(rect.width))
      height = Math.max(1, Math.floor(rect.height))
      const dpr = Math.min(2, typeof window === 'undefined' ? 1 : window.devicePixelRatio || 1)
      canvas.width = Math.max(1, Math.floor(width * dpr))
      canvas.height = Math.max(1, Math.floor(height * dpr))
      canvas.style.width = `${width}px`
      canvas.style.height = `${height}px`
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
      const count = Math.min(72, Math.max(20, Math.floor((width * height) / 24000)))
      motes = Array.from({ length: count }, (_, index) => makeMote(width, height, index))
      syncLoop()
    }

    const onVisibility = () => {
      pageVisible = document.visibilityState !== 'hidden'
      syncLoop()
    }
    const onMotion = () => {
      reduced = motionQuery?.matches ?? false
      syncLoop()
    }

    resize()
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(resize)
    observer?.observe(stage)
    if (typeof window !== 'undefined' && !observer) window.addEventListener('resize', resize)
    const intersection = typeof IntersectionObserver === 'undefined'
      ? undefined
      : new IntersectionObserver((entries) => {
          onScreen = entries[0]?.isIntersecting ?? true
          syncLoop()
        })
    intersection?.observe(canvas)
    if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisibility)
    motionQuery?.addEventListener?.('change', onMotion)

    return () => {
      if (raf) cancelAnimationFrame(raf)
      observer?.disconnect()
      intersection?.disconnect()
      if (typeof window !== 'undefined' && !observer) window.removeEventListener('resize', resize)
      if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibility)
      motionQuery?.removeEventListener?.('change', onMotion)
    }
  }, [palette])

  return (
    <canvas
      ref={canvasRef}
      aria-hidden="true"
      className="zrcin-graph-fx pointer-events-none absolute inset-0"
    />
  )
}
