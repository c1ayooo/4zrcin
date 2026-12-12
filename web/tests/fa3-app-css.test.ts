// FA3 global stylesheet contract.
//
// `app.css` is the design system's single file: the component-library tokens, the one
// card/type ramp, and the global behaviours every panel inherits. It is also the
// file where a well-meaning cleanup can silently move the product's visual
// identity, so this suite pins two things at once:
//
//   1. the tokens (and therefore the component-library look) are byte-for-value stable;
//   2. the modern platform behaviours the graph/global pass added are present,
//      and the patterns the guidance explicitly warns against are absent.
//
// It is a contract test, not a rendering test: jsdom is not part of this repo's
// test stack, so the file is the unit under test.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

// Comments are stripped first: the file documents the pitfalls it avoids, so a
// naive `includes('100vh')` would match the explanation rather than the code.
const css = readFileSync(fileURLToPath(new URL('../src/app.css', import.meta.url)), 'utf8').replace(
  /\/\*[\s\S]*?\*\//g,
  '',
)

function token(name: string, scope: 'light' | 'dark'): string | null {
  // The light tokens are the first `:root { … }`, the dark ones are `.dark { … }`.
  const start = scope === 'light' ? css.indexOf(':root {') : css.indexOf('.dark {')
  assert.ok(start >= 0, `${scope} token block is reachable`)
  const end = css.indexOf('\n}', start)
  const block = css.slice(start, end)
  const match = new RegExp(`${name}:\\s*([^;]+);`).exec(block)
  return match ? match[1].trim() : null
}

test('the component-library tokens keep their exact values in both themes', () => {
  // A representative cross-section: background/card/primary/ink/radius. If a
  // component pass ever needs a new colour it adds one; it never retunes these.
  // Both themes are the cold palette (2026-12-09): a cold-white light canvas and
  // a cold cyan brand hue — the dark surfaces sit a step toward blue.
  assert.equal(token('--radius', 'light'), '6px')
  assert.equal(token('--background', 'light'), '#f2f5f9')
  assert.equal(token('--card', 'light'), '#ffffff')
  assert.equal(token('--primary', 'light'), '#0b5f8a')
  assert.equal(token('--ink-1', 'light'), '#101822')
  assert.equal(token('--border', 'light'), '#d3dce5')

  assert.equal(token('--background', 'dark'), '#05070a')
  assert.equal(token('--surface-1', 'dark'), '#070a0f')
  assert.equal(token('--card', 'dark'), '#080b10')
  assert.equal(token('--primary', 'dark'), '#9cd0ff')
  assert.equal(token('--primary-solid', 'dark'), '#9cd0ff')
  assert.equal(token('--ink-1', 'dark'), '#d8e0ea')
  assert.equal(token('--ink-3', 'dark'), '#6f7b8a')
  assert.equal(token('--warning', 'dark'), '#ffad5e')
  assert.equal(token('--review', 'dark'), '#f0a6c4')
})

test('the console scale follows the FORGE board: compact controls and a 4px ladder', () => {
  // Failure mode: a page restyle reintroduces oversized 36–40px controls or
  // clamp()-driven spacing, so the console stops matching the big screen.
  // Boundary: these are global tokens; graph overlays may still use container
  // units for hit-area geometry inside the map.
  for (const [name, value] of [
    ['--zrcin-control', '32px'], ['--zrcin-control-sm', '28px'],
    ['--zrcin-control-pad', '12px'], ['--zrcin-control-pad-sm', '8px'],
    ['--zrcin-space-1', '4px'], ['--zrcin-space-2', '8px'], ['--zrcin-space-3', '12px'],
    ['--zrcin-space-4', '16px'], ['--zrcin-space-6', '24px'], ['--zrcin-space-8', '32px'],
  ] as const) {
    assert.equal(token(name, 'light'), value, `${name} is the shared big-screen scale`)
  }
  const cards = /\.zrcin-metric-cards\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
  assert.match(cards, /gap:\s*var\(--zrcin-space-3\)/, 'metric spacing uses the shared ladder')
  assert.equal(/clamp\(/.test(cards), false, 'metric spacing no longer drifts')
  assert.match(css, /\.zrcin-metric-cards > \*\s*\{[^}]*border-radius:\s*var\(--radius-md\)/)
})

test('graph/palette.ts 的兜底色仍是 .dark 令牌的同一组值', () => {
  // 失败原因：图谱画布 SSR/无 DOM 时直接取 CANVAS 兜底；它一旦和大屏基准
  // 漂移，同一项目在图谱页与态势页会出现两套冰蓝/琥珀/薄荷。边界：只比对
  // CANVAS 里显式列出的角色，translucent/color-mix 派生色不在这里重复断言。
  const src = readFileSync(fileURLToPath(new URL('../src/graph/palette.ts', import.meta.url)), 'utf8')
  const block = /export const CANVAS = \{([\s\S]*?)\n\}/.exec(src)?.[1] ?? ''
  assert.ok(block, 'CANVAS 兜底块可解析')
  const roles: Record<string, string> = {
    background: '--background', surface: '--card', hairline: '--hairline',
    ink: '--ink-1', ink2: '--ink-2', ink3: '--ink-3',
    primary: '--primary', success: '--success', warning: '--warning',
    caution: '--caution', info: '--info', review: '--review', ai: '--ai', stopped: '--stopped',
  }
  for (const [key, name] of Object.entries(roles)) {
    const value = new RegExp(`${key}: '(#[0-9a-fA-F]{6})'`).exec(block)?.[1] ?? null
    assert.equal(value, token(name, 'dark'), `CANVAS.${key} 应与 ${name} 同值`)
  }
  for (let i = 1; i <= 8; i += 1) {
    const value = new RegExp(`actor${i}: '(#[0-9a-fA-F]{6})'`).exec(block)?.[1] ?? null
    assert.equal(value, token(`--actor-${i}`, 'dark'), `CANVAS.actor${i} 应与 --actor-${i} 同值`)
  }
})

// ---- colour quality gate (WCAG) ------------------------------------------
//
// The palette above pins identity; these tests pin *quality*. They parse the
// tokens out of app.css and compute the WCAG numbers, so a future retune cannot
// quietly ship text or a CTA label below AA, or park a verdict colour on the
// brand hue.

function channel(hex: string): [number, number, number] {
  const m = /^#([0-9a-f]{6})$/i.exec(hex.trim())
  assert.ok(m, `not a hex colour: ${hex}`)
  const n = Number.parseInt(m[1], 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

function srgb(value: number): number {
  const v = value / 255
  return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4
}

function luminance(hex: string): number {
  const [r, g, b] = channel(hex)
  return 0.2126 * srgb(r) + 0.7152 * srgb(g) + 0.0722 * srgb(b)
}

function contrast(a: string, b: string): number {
  const la = luminance(a)
  const lb = luminance(b)
  const [hi, lo] = la >= lb ? [la, lb] : [lb, la]
  return (hi + 0.05) / (lo + 0.05)
}

function hue(hex: string): number {
  const [r0, g0, b0] = channel(hex)
  const [r, g, b] = [r0 / 255, g0 / 255, b0 / 255]
  const max = Math.max(r, g, b)
  const min = Math.min(r, g, b)
  if (max === min) return 0
  const d = max - min
  let h: number
  if (max === r) h = ((g - b) / d) % 6
  else if (max === g) h = (b - r) / d + 2
  else h = (r - g) / d + 4
  const deg = h * 60
  return deg < 0 ? deg + 360 : deg
}

function hueDistance(a: string, b: string): number {
  const d = Math.abs(hue(a) - hue(b))
  return Math.min(d, 360 - d)
}

test('body text meets AA contrast on the canvas in both themes', () => {
  // The ink ladder and the muted copy are the only text colours; each must stay
  // readable on the canvas it renders over, including 11px meta set in ink-3.
  for (const scope of ['light', 'dark'] as const) {
    const canvas = token('--background', scope)!
    for (const role of ['--ink-1', '--ink-2', '--ink-3', '--muted-foreground']) {
      const value = token(role, scope)!
      assert.ok(
        contrast(value, canvas) >= 4.5,
        `${scope} ${role} (${value}) on ${canvas} is ${contrast(value, canvas).toFixed(2)}:1, needs ≥4.5`,
      )
    }
  }
})

test('solid CTA fills keep AA contrast with their label colour', () => {
  // primary-solid is the CTA fill; destructive is a solid button variant too.
  // Both pairs must pass AA so a retune of either side alone fails here.
  for (const scope of ['light', 'dark'] as const) {
    for (const [fill, label] of [
      ['--primary-solid', '--primary-foreground'],
      ['--destructive', '--destructive-foreground'],
    ] as const) {
      const bg = token(fill, scope)!
      const fg = token(label, scope)!
      assert.ok(
        contrast(bg, fg) >= 4.5,
        `${scope} ${fill} (${bg}) with ${label} (${fg}) is ${contrast(bg, fg).toFixed(2)}:1, needs ≥4.5`,
      )
    }
  }
})

test('semantic verdict hues keep ≥30° distance from the brand hue', () => {
  // The brand hue owns "go / active". A verdict colour sitting on the same hue
  // reads as brand feedback instead of a verdict (the old teal review sat 14°
  // from the new cyan primary). The distance is hue-circle distance, so a
  // rose at 335° vs cyan at 186° counts as 149°, not 149 vs 174 confusion.
  const verdicts = ['--success', '--warning', '--caution', '--info', '--review', '--ai', '--stopped'] as const
  for (const scope of ['light', 'dark'] as const) {
    const primary = token('--primary', scope)!
    for (const role of verdicts) {
      const value = token(role, scope)!
      const d = hueDistance(value, primary)
      assert.ok(
        d >= 30,
        `${scope} ${role} (${value}, hue ${hue(value).toFixed(0)}°) is ${d.toFixed(0)}° from primary (${primary}, hue ${hue(primary).toFixed(0)}°), needs ≥30°`,
      )
    }
  }
})

test('destructive is its own hue, not a copy of primary', () => {
  // In the vermillion era the light theme used the same red for brand and
  // danger, so "primary" literally was "destructive". The cold primary must
  // never collapse back into the danger hue.
  for (const scope of ['light', 'dark'] as const) {
    assert.notEqual(token('--primary', scope), token('--destructive', scope))
  }
})

test('executor identity colours exist in both themes and are registered', () => {
  // --actor-1..8 encode "who" on the situation page. They are identity, never
  // verdicts: they must exist in both scopes (the canvas reads the dark values
  // as fallback) and be registered in @theme inline so `text-actor-N` classes
  // generate.
  for (const scope of ['light', 'dark'] as const) {
    for (let i = 1; i <= 8; i += 1) {
      const value = token(`--actor-${i}`, scope)
      assert.ok(value, `${scope} --actor-${i} is missing`)
      assert.match(value!, /^#[0-9a-f]{6}$/i, `${scope} --actor-${i} must be a complete hex colour`)
    }
  }
  const themeBlock = css.slice(css.indexOf('@theme inline'))
  for (let i = 1; i <= 8; i += 1) {
    assert.ok(themeBlock.includes(`--color-actor-${i}: var(--actor-${i})`), `--color-actor-${i} is not registered in @theme inline`)
  }
})

test('the shell declares its colour scheme and never reintroduces viewport units', () => {
  assert.match(css, /color-scheme:\s*dark/)
  assert.match(css, /html:not\(\.dark\)\s*\{[^}]*color-scheme:\s*light/)
  // 100vh was the bug: it ignores the page header and the mobile URL bar. The
  // stage uses container units instead, so the file must not contain it at all.
  assert.equal(css.includes('100vh'), false, 'no 100vh in the shell stylesheet')
  assert.equal(css.includes('100vw'), false, 'no 100vw in the shell stylesheet')
})

test('the app shell handles the dynamic viewport and the device safe area', () => {
  // Dynamic viewport units, with the static 100% kept as the fallback.
  assert.match(css, /@supports \(height: 100dvh\)\s*\{[\s\S]*?height:\s*100dvh/)
  assert.match(css, /env\(safe-area-inset-bottom, 0px\)/)
  assert.match(css, /env\(safe-area-inset-top, 0px\)/)
  assert.match(css, /env\(safe-area-inset-right, 0px\)/)
})

test('scroll regions reserve their gutter and never chain their scroll', () => {
  // The viewport stays fixed and leaves the full width to the shell.
  const root = /html\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
  assert.match(root, /overflow:\s*hidden/)
  assert.match(root, /overscroll-behavior:\s*none/)
  assert.doesNotMatch(root, /scrollbar-gutter/)
  // Nested regions contain instead: inner scrolling must not move the page.
  assert.match(css, /\.zrcin-scroll\s*\{[^}]*overscroll-behavior:\s*contain/)
  assert.match(css, /\.zrcin-scroll\s*\{[^}]*scrollbar-gutter:\s*stable/)
  assert.match(css, /\.zrcin-graph-overlay-scroll\s*\{[^}]*overscroll-behavior:\s*contain/)
})

test('the graph stage is a size container, not a viewport breakpoint', () => {
  assert.match(css, /container:\s*graph\s*\/\s*size/)
  // Inline- and block-size container units for the overlays.
  assert.match(css, /100cqi/)
  assert.match(css, /100cqb/)
  // Every graph overlay decision the old code made with `sm:`/`md:` is a
  // container query now.
  // (The toolbar has no wide-map variant any more: it is the same icon row at
  // every width, so there is no >= 42rem rule left to pin.)
  for (const query of ['inline-size < 40rem', 'inline-size < 44rem']) {
    assert.ok(css.includes(query), `container query for ${query}`)
  }
  assert.match(css, /@container graph \(inline-size >= 44rem\)/)
  // Coarse pointers get the 24px minimum target for the dock resize handle.
  assert.match(css, /@media \(pointer: coarse\)\s*\{[^}]*zrcin-dock-handle/)
  // The bottom-left overlay stack is bounded to the map box, so an expanded
  // legend scrolls inside the map instead of being clipped under the page
  // banner with its collapse control unreachable.
  assert.match(css, /--graph-overlay-height:\s*calc\(100cqb[^;]*--graph-footer-space/)
  assert.match(css, /\.zrcin-graph-stack\s*\{[^}]*max-block-size:[^;]*--graph-overlay-height/)
})

test('graph overlays use cold-light frames around the inert particle canvas', () => {
  // Failure mode: a well-meant restyle drops the inert decorator into the
  // pointer path or gives the map overlays a different corner from the rest
  // of the console. Boundary: only graph-stage overlays get this FORGE-tinted
  // frame; their radius still comes from the shared ladder.
  assert.match(css, /\.zrcin-graph-fx\s*\{[^}]*pointer-events:\s*none/)
  assert.match(css, /\.zrcin-graph-stage \.zrcin-graph-filter[\s\S]*?border-radius:\s*var\(--radius-sm\)/)
  assert.match(css, /\.zrcin-graph-stage \.zrcin-graph-stack > \.zrcin-scroll > \*::before/)
  assert.match(css, /--graph-line-2:\s*var\(--forge-line-2\)/)
  assert.match(css, /width:\s*9px;\s*height:\s*9px;/)
  // The frame is static: the map canvas owns motion, so no card keyframes.
  const keyframes = [...css.matchAll(/@keyframes\s+(zrcin-[\w-]+)/g)].map((match) => match[1])
  assert.deepEqual(keyframes, ['zrcin-progress'], 'no card animation keyframes were added')
})

test('reduced motion is a global backstop, not the forbidden duration override', () => {
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)/)
  // Persistent (infinite) decorative motion stops...
  assert.match(css, /animation-iteration-count:\s*1 !important/)
  // ...while colour feedback stays, which is what the guidance asks for.
  assert.match(css, /transition:\s*color 120ms ease, background-color 120ms ease, border-color 120ms ease/)
  // The guidance calls out a global `animation-duration: 0.01ms` as actively
  // harmful; the backstop must never use it.
  assert.equal(/animation-duration:\s*0?\.0*1m?s/.test(css), false, 'no global 0.01ms duration override')
})

test('the bottom dock is a solid card, not glass decoration', () => {
  // Failure mode: a literal reading of the glassmorphism brief adds backdrop
  // blur, an ambient glow or a full capsule radius to the fixed strip, which
  // makes a dense operations surface unreadable and breaks the shared radius.
  const dock = /\.zrcin-action-dock\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
  assert.ok(dock, 'dock rule is present')
  assert.match(dock, /position:\s*fixed/)
  assert.match(dock, /background:\s*var\(--card\)/)
  assert.match(dock, /border:\s*1px solid var\(--border\)/)
  assert.match(dock, /border-radius:\s*var\(--radius-lg\)/)
  assert.doesNotMatch(dock, /backdrop-filter|filter:|blur\(|radial-gradient/)
})

test('the restrained effects park under reduced motion', () => {
  const block = css.slice(css.lastIndexOf('@media (prefers-reduced-motion: reduce)'))
  for (const selector of ['.zrcin-tab-glide', '.zrcin-card-touch', '.zrcin-filter-tile']) {
    assert.ok(block.includes(selector), `${selector} is disabled under reduced motion`)
  }
  assert.match(block, /\.zrcin-filter-tile\[aria-pressed='true'\]\s*\{[^}]*transform:\s*none/)
})

test('navigation and page bodies are not animated', () => {
  // View Transitions are gone on purpose: the browser snapshotted the page
  // before React committed the route change, so the cross-fade ran between two
  // identical frames and the real change appeared after it (a page-wide flash),
  // while adding a snapshot pass plus 120–160ms to every switch.
  assert.equal(css.includes('view-transition'), false, 'no View Transitions rules')
  // The decorative primitives that used to fade/stagger/scan panel content in.
  // Panels, rows and notices now appear in place, instantly.
  for (const legacy of [
    'zrcin-rise',
    'zrcin-stagger',
    'zrcin-scan-track',
    'zrcin-slide-in',
    'zrcin-live',
    'zrcin-breath',
    'zrcin-ripple',
    'zrcin-operation-dialog',
    'zrcin-operation-success',
  ]) {
    assert.equal(css.includes(`.${legacy}`), false, `.${legacy} must stay removed`)
  }
  // One animation is left, and it reports a real in-flight state: the progress
  // bar of a pending destructive action.
  const animations = [...css.matchAll(/animation:\s*(zrcin-[\w-]+)/g)].map((match) => match[1])
  assert.deepEqual(animations, ['zrcin-progress'], 'the pending-action progress bar is the only keyframe animation')
  // It still parks under reduced motion.
  assert.match(css, /\.zrcin-progress-indeterminate\s*\{[^}]*animation:\s*none/)
})

test('the big screen signal colours are real tokens in both themes', () => {
  // Hot and live come from the big screen, but they are not decorations: hot
  // marks "right now" and live marks "connected". Dark keeps the source values.
  assert.equal(token('--signal-attention', 'dark'), token('--warning', 'dark'))
  assert.equal(token('--signal-live', 'dark'), token('--success', 'dark'))
  for (const scope of ['light', 'dark'] as const) {
    const bg = token('--background', scope)!
    for (const role of ['--signal-attention', '--signal-live']) {
      const value = token(role, scope)!
      assert.ok(
        contrast(value, bg) >= 4.5,
        `${scope} ${role} (${value}) on ${bg} is ${contrast(value, bg).toFixed(2)}:1`,
      )
    }
  }
  assert.match(css, /--color-signal-attention:\s*var\(--signal-attention\)/)
  assert.match(css, /--color-signal-live:\s*var\(--signal-live\)/)
})

test('sidebar navigation fades in the mounted workspace without View Transitions', () => {
  // Failure mode: restoring startViewTransition flashes two identical frames;
  // animating transform would move the graph canvas and invalidate its cached
  // hit box. Only opacity changes, and reduced motion skips it entirely.
  assert.match(css, /\.zrcin-view-enter/)
  assert.match(css, /\.zrcin-view-enter\s*\{\s*opacity:\s*1;\s*transition:\s*opacity 140ms ease-out;/)
  assert.match(css, /@starting-style\s*\{\s*\.zrcin-view-enter\s*\{\s*opacity:\s*0/)
  assert.match(css, /@media \(prefers-reduced-motion: reduce\)\s*\{\s*\.zrcin-view-enter\s*\{\s*transition:\s*none/)
  assert.equal(css.includes('view-transition'), false)
})

test('graph overlays reuse the big screen panel recipe', () => {
  // Failure mode: a graph card drifts back to a rounded, opaque card while the
  // situation page keeps the instrument panel, so the same console looks like
  // two products. Boundary: only the graph stage's local tokens and corner
  // marks are pinned here; the global card token stays shared.
  for (const [name, value] of [
    ['--graph-panel', '--forge-panel'],
    ['--graph-card', '--forge-card'],
    ['--graph-line', '--forge-line'],
    ['--graph-line-2', '--forge-line-2'],
  ] as const) {
    assert.ok(css.includes(`${name}: var(${value})`), `${name} must share the FORGE panel token`)
  }
  for (const name of ['--forge-panel', '--forge-card', '--forge-line', '--forge-line-2', '--forge-ink-3', '--forge-on-accent']) {
    assert.ok(token(name, 'light'), `${name} must have a light value`)
    assert.ok(token(name, 'dark'), `${name} must have a dark value`)
  }
  const overlay = /\.zrcin-graph-stage \.zrcin-graph-filter,([\s\S]*?)\.zrcin-graph-stage \.zrcin-graph-stack > \.zrcin-scroll > \* \{([\s\S]*?)\}/.exec(css)
  assert.ok(overlay, 'the graph overlay selector list is reachable')
  assert.match(overlay![2], /border:\s*1px solid var\(--graph-line\)/)
  assert.match(overlay![2], /border-radius:\s*var\(--radius-sm\)/)
  assert.match(overlay![2], /background-color:\s*var\(--graph-panel\)/)
  assert.match(css, /\.zrcin-graph-stack > \.zrcin-scroll > \* \{\s*background-color:\s*var\(--graph-card\)/)
  assert.match(css, /width:\s*9px;\s*height:\s*9px;/)
})

test('the console and the situation board paint the same bundled faces', () => {
  // Failure mode: the console drifts back to a system stack while the FORGE
  // board keeps its own faces, so the two surfaces look like different products
  // and Chinese renders in whatever static "Noto Sans SC" the OS installed —
  // the board's webfont had the full weight axis, every other page did not.
  // The CJK face is bundled for the same reason JetBrains Mono is: the glyphs
  // must not depend on the viewer's machine.
  // Boundary: only the leading families and the bundled imports are pinned; the
  // rest of each fallback chain is free.
  const forge = readFileSync(
    fileURLToPath(new URL('../src/situation/forge/forge.css', import.meta.url)),
    'utf8',
  )
  const bundled = [
    '@fontsource/jetbrains-mono/latin-400.css',
    '@fontsource/jetbrains-mono/latin-500.css',
    '@fontsource/jetbrains-mono/latin-700.css',
    '@fontsource/jetbrains-mono/latin-800.css',
    '@fontsource-variable/noto-sans-sc/wght.css',
    '@fontsource/syncopate/latin-400.css',
    '@fontsource/syncopate/latin-700.css',
  ]
  for (const face of bundled) {
    assert.ok(css.includes(`"${face}"`), `${face} is imported by app.css`)
  }
  assert.match(css, /--font-sans:\s*"JetBrains Mono",\s*"Noto Sans SC Variable",\s*"Noto Sans SC"/)
  assert.match(css, /--font-mono:\s*"JetBrains Mono",\s*"Noto Sans SC Variable"/)
  for (const token of ['--mono', '--cjk', '--display']) {
    const board = new RegExp(`${token}:([^;]*);`).exec(forge)
    assert.ok(board, `${token} is declared on the board`)
    assert.match(board![1], /"Noto Sans SC Variable"/, `${token} names the bundled CJK face`)
  }
  assert.match(/--mono:([^;]*);/.exec(forge)![1], /"JetBrains Mono"/, 'the board leads with JetBrains Mono')
  // A CDN request would make the board's glyphs depend on network reachability.
  assert.equal(/fonts\.googleapis\.com|fonts\.gstatic\.com/.test(css), false)
  const boardSource = readFileSync(
    fileURLToPath(new URL('../src/situation/forge/ForgeSituation.tsx', import.meta.url)),
    'utf8',
  )
  assert.equal(/fonts\.googleapis\.com|fonts\.gstatic\.com/.test(boardSource), false, 'the board loads no remote font')
})
