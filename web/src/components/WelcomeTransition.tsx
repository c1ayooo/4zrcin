// 登录后首次进入的视差转场（UI 规范 §11.3 的唯一动效例外）。
//
// 三幕结构（总 2.4s）：
//   1. 品牌确认 0–600ms   字标在画布中心淡入；
//   2. 视差下潜 600–1900ms 三层以不同速率上滚拉开纵深，速率差即纵深：深场网格最慢、
//      数据场居中、前景骨架最快；品牌保持居中稳定；
//   3. 无缝交棒 1900–2400ms 场景淡出，字标 FLIP 飞向 rail 的 Brand 锁排位置，
//      落点与真实品牌元素重合后卸载遮罩 —— 终点帧与页面首帧同构。
//
// 实现约束：
// - 动效全部走 Web Animations API，不向 app.css 添加关键帧（fa3 契约测试把
//   `animation:` 钉死为唯一的 zrcin-progress）；
// - 字标走 rail Brand 同款 CSS mask（.zrcin-wordmark），颜色随主题 token，
//   不做 filter 反色；
// - reduced-motion 退化为「品牌淡入 → 直切」，无位移；
// - 任意按键 / 点击 / 滚轮立即跳过；单会话仅播一次（见 lib/welcome.ts）。
import { useEffect, useRef, useState } from 'react'
import { consumeWelcomeReturn, markWelcomePlayed, welcomePlayed } from '@/lib/welcome'

// 页面加载期只评估一次：放在 React 之外，StrictMode 的双重渲染不能把触发信号
// 消费两次（第二次会读到已清除的标记而错过转场）。
const TRIGGERED = consumeWelcomeReturn()

const BRAND_IN_MS = 600
const DIVE_MS = 1300
const HANDOFF_MS = 500

/** 视差层的目标位移（vh）：离视口越近滚得越快。 */
const LAYER_DRIFT = { deep: -45, field: -80, front: -120 } as const

export function WelcomeTransition() {
  const [active, setActive] = useState(() => TRIGGERED && !welcomePlayed())
  const rootRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    if (!active) return
    markWelcomePlayed()
    const root = rootRef.current
    if (!root) return

    const reduced =
      typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
    const canAnimate = typeof root.animate === 'function'

    let done = false
    let timer = 0
    const cleanups: Array<() => void> = []
    const finish = () => {
      if (done) return
      done = true
      for (const off of cleanups.splice(0)) off()
      setActive(false)
    }
    cleanups.push(() => window.clearTimeout(timer))

    // 任意输入立即跳过：落到终点态（页面在遮罩之下已经挂载）。
    for (const type of ['keydown', 'pointerdown', 'wheel'] as const) {
      const handler = () => finish()
      window.addEventListener(type, handler, { capture: true, once: true })
      cleanups.push(() => window.removeEventListener(type, handler, { capture: true }))
    }

    const layers = root.querySelectorAll<HTMLElement>('[data-welcome-layer]')
    const hero = root.querySelector<HTMLElement>('[data-welcome-brand]')

    if (!reduced && canAnimate && hero) {
      const easing = 'cubic-bezier(0.22, 1, 0.36, 1)'
      for (const layer of layers) {
        const drift = Number(layer.dataset.drift ?? 0)
        const anim = layer.animate(
          [{ transform: 'translate(0, 0)' }, { transform: `translate(0, ${drift}vh)` }],
          { duration: DIVE_MS, delay: BRAND_IN_MS, easing, fill: 'forwards' },
        )
        cleanups.push(() => anim.cancel())
      }
      const intro = hero.animate(
        [{ opacity: 0, transform: 'scale(0.96)' }, { opacity: 1, transform: 'scale(1)' }],
        { duration: BRAND_IN_MS, easing: 'cubic-bezier(0.33, 0, 0.2, 1)', fill: 'forwards' },
      )
      cleanups.push(() => intro.cancel())

      timer = window.setTimeout(() => {
        if (done) return
        for (const layer of layers) {
          const fade = layer.animate([{ opacity: 1 }, { opacity: 0 }], {
            duration: 320,
            easing: 'ease-out',
            fill: 'forwards',
          })
          cleanups.push(() => fade.cancel())
        }
        // 交棒：字标飞向 rail 里真实的 Brand（等大替换），找不到目标就整体淡出。
        const target = pickBrandTarget()
        const from = hero.getBoundingClientRect()
        const to = target?.getBoundingClientRect()
        if (to && to.width > 0 && from.width > 0 && to.width < from.width) {
          hero.style.transformOrigin = 'top left'
          const sx = to.width / from.width
          const fly = hero.animate(
            [
              { transform: 'translate(0, 0) scale(1)' },
              { transform: `translate(${to.left - from.left}px, ${to.top - from.top}px) scale(${sx})` },
            ],
            { duration: HANDOFF_MS, easing, fill: 'forwards' },
          )
          cleanups.push(() => fly.cancel())
        } else {
          const out = root.animate([{ opacity: 1 }, { opacity: 0 }], { duration: 300, easing: 'ease-out', fill: 'forwards' })
          cleanups.push(() => out.cancel())
        }
        timer = window.setTimeout(finish, HANDOFF_MS + 40)
      }, BRAND_IN_MS + DIVE_MS)
    } else {
      // reduced-motion 或不支持 WAA：品牌原位淡入后直切，只保留颜色类反馈。
      root.style.opacity = '0'
      const raf = requestAnimationFrame(() => {
        root.style.transition = 'opacity 240ms ease'
        root.style.opacity = '1'
      })
      cleanups.push(() => cancelAnimationFrame(raf))
      timer = window.setTimeout(() => {
        root.style.transition = 'opacity 200ms ease'
        root.style.opacity = '0'
        timer = window.setTimeout(finish, 220)
      }, 800)
    }

    return () => {
      done = true
      for (const off of cleanups.splice(0)) off()
    }
  }, [active])

  if (!active) return null

  return (
    <div
      ref={rootRef}
      data-testid="welcome-transition"
      role="presentation"
      aria-hidden="true"
      className="fixed inset-0 z-[90] overflow-hidden bg-background"
    >
      {/* L0 深场：等距网格（复用 rail 的 zrcin-grid，hairline 色），转场中透明度压低 */}
      <div
        data-welcome-layer
        data-drift={LAYER_DRIFT.deep}
        className="zrcin-grid absolute inset-x-0 top-0 h-[220vh] opacity-40"
      />
      {/* L2 数据场：细线轨迹与节点，抽象链路 */}
      <div data-welcome-layer data-drift={LAYER_DRIFT.field} className="absolute inset-x-0 top-0 h-[220vh]">
        {FIELD_ROWS.map(([top, nodes], i) => (
          <div key={i} className="absolute inset-x-0 h-px bg-hairline" style={{ top: `${top}%` }}>
            {nodes.map(([left, brand], j) => (
              <span
                key={j}
                className={brand ? 'absolute h-1 w-1 rounded-full bg-primary/60' : 'absolute h-1 w-1 rounded-full bg-ink-3/40'}
                style={{ left: `${left}%`, top: '-2px' }}
              />
            ))}
          </div>
        ))}
      </div>
      {/* L3 前景：指标骨架块，最快一层 */}
      <div data-welcome-layer data-drift={LAYER_DRIFT.front} className="absolute inset-x-0 top-0 h-[220vh]">
        {FRONT_BLOCKS.map(([left, top, w, h], i) => (
          <div
            key={i}
            className="absolute rounded-xl border border-hairline bg-surface-2/60"
            style={{ left: `${left}%`, top: `${top}%`, width: `${w}px`, height: `${h}px` }}
          />
        ))}
      </div>
      {/* L1 品牌层：与 rail 的 Brand 同一资产、同一锁排（CSS mask，色随主题） */}
      <div className="absolute inset-0 flex items-center justify-center">
        <span data-welcome-brand className="zrcin-wordmark block select-none" style={{ width: 176 }} />
      </div>
    </div>
  )
}

/** rail / 窄屏顶栏里真实渲染出来的 Brand（mask span）：转场字标的交棒目标。 */
function pickBrandTarget(): HTMLElement | null {
  if (typeof document === 'undefined') return null
  for (const el of document.querySelectorAll<HTMLElement>('.zrcin-rail-brand .zrcin-wordmark, header.zrcin-rail .zrcin-wordmark')) {
    if (el.getBoundingClientRect().width > 0) return el
  }
  return null
}

// 确定性布点（不用 Math.random）：每次播放同一构图，视觉稳定，也可快照断言。
const FIELD_ROWS: Array<[number, Array<[number, boolean]>]> = [
  [18, [[12, false], [58, true], [86, false]]],
  [32, [[24, true], [70, false]]],
  [46, [[8, false], [40, false], [76, true]]],
  [61, [[30, true], [64, false]]],
  [76, [[16, false], [52, false], [90, false]]],
  [91, [[44, true]]],
]

const FRONT_BLOCKS: Array<[number, number, number, number]> = [
  [8, 108, 220, 88],
  [30, 116, 180, 72],
  [52, 110, 240, 96],
  [74, 118, 160, 64],
]
