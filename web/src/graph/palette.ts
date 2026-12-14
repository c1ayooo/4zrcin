// The standalone renderer also runs without a DOM. The console reads the same
// roles from app.css before drawing either canvas. The hex values mirror the
// dark theme tokens (the product face); executor identity slots come from the
// same tokens (--actor-1..8) and carry no verdict meaning.
export const CANVAS = {
  background: '#05070a',
  surface: '#080b10',
  hairline: '#111823',
  ink: '#d8e0ea',
  ink2: '#97a3b2',
  ink3: '#6f7b8a',
  primary: '#9cd0ff',
  success: '#86e3b6',
  warning: '#ffad5e',
  caution: '#ff9f8c',
  info: '#b9a6ff',
  review: '#f0a6c4',
  ai: '#d6df7c',
  stopped: '#ff9f8c',
  actor1: '#8fe3b9',
  actor2: '#8cc8ff',
  actor3: '#f2b872',
  actor4: '#f0a6c4',
  actor5: '#72d4d0',
  actor6: '#b9a6ff',
  actor7: '#d6df7c',
  actor8: '#ff9f8c',
}

const tokens: Record<keyof typeof CANVAS, string> = {
  background: '--background',
  surface: '--card',
  hairline: '--hairline',
  ink: '--ink-1',
  ink2: '--ink-2',
  ink3: '--ink-3',
  primary: '--primary',
  success: '--success',
  warning: '--warning',
  caution: '--caution',
  info: '--info',
  review: '--review',
  ai: '--ai',
  stopped: '--stopped',
  actor1: '--actor-1',
  actor2: '--actor-2',
  actor3: '--actor-3',
  actor4: '--actor-4',
  actor5: '--actor-5',
  actor6: '--actor-6',
  actor7: '--actor-7',
  actor8: '--actor-8',
}

export function readGraphPalette(style: Pick<CSSStyleDeclaration, 'getPropertyValue'>): GraphPalette {
  const colors = { ...CANVAS }
  for (const role of Object.keys(tokens) as (keyof typeof tokens)[]) {
    colors[role] = style.getPropertyValue(tokens[role]).trim() || colors[role]
  }
  return graphPalette(colors)
}

function translucent(color: string, percent: number): string {
  return `color-mix(in srgb, ${color} ${percent}%, transparent)`
}

function graphPalette(colors: typeof CANVAS) {
  const facts: Record<string, string> = {
    vuln: colors.primary, cred: colors.ai, host: colors.info, service: colors.success,
    loot: colors.warning, artifact: colors.caution, note: colors.ink3,
  }
  const intents: Record<string, string> = {
    running: colors.primary, pending: colors.warning, waiting: colors.warning,
    done: colors.success,
    parked: colors.ink3, stopped: colors.stopped,
  }
  return {
    colors,
    facts,
    intents,
    actors: [
      colors.actor1, colors.actor2, colors.actor3, colors.actor4,
      colors.actor5, colors.actor6, colors.actor7, colors.actor8,
    ],
    edges: {
      produced: translucent(colors.primary, 45),
      brief: translucent(colors.ink3, 65),
      host: translucent(colors.ink3, 50),
      goal: translucent(colors.warning, 62),
      premise: translucent(colors.info, 72),
      premiseBlocked: translucent(colors.primary, 85),
      reference: translucent(colors.success, 82),
      pin: translucent(colors.success, 95),
      supports: translucent(colors.warning, 70),
    },
    boundaries: {
      not_loaded: colors.ink3,
      missing: translucent(colors.primary, 72),
      withdrawn: translucent(colors.warning, 72),
    },
    goals: { met: colors.success, open: colors.warning },
    rings: {
      keyboard: translucent(colors.info, 95),
      review: translucent(colors.warning, 90),
      match: translucent(colors.primary, 70),
      activeMatch: translucent(colors.primary, 95),
      hover: translucent(colors.ink, 55),
      selection: translucent(colors.ink, 95),
    },
    originMarker: translucent(colors.ink, 90),
    helperMarker: translucent(colors.ink, 80),
    dots: translucent(colors.ink3, 18),
    band: translucent(colors.ink3, 5),
    divider: translucent(colors.ink3, 20),
    labelBg: translucent(colors.background, 90),
    labelInk: translucent(colors.ink, 92),
    sealed: `color-mix(in srgb, ${colors.success} 9%, ${colors.surface})`,
    minimapDim: translucent(colors.ink3, 26),
  }
}

export type GraphPalette = ReturnType<typeof graphPalette>
export const DEFAULT_GRAPH_PALETTE = graphPalette(CANVAS)
