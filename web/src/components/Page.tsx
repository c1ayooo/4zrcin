import { Children, Fragment, createContext, isValidElement, useContext, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Check, LogOut, Moon, Palette, Sun } from 'lucide-react'
import { cn, SERIES, useTheme } from '@cyber/theme'
import { buttonVariants, Callout } from '@cyber/ui'
import { useScrollMemory } from '@/lib/view-memory'

/**
 * Project-level chrome injected into every page header while a project is open:
 * the live board counters and the controls that act on the whole engagement
 * (pause/resume, new direction, run a round). The project shell no longer draws
 * a second title bar of its own — one banner per page.
 *
 * Header hierarchy (top → bottom, strongest → weakest):
 *   1. the page title           20px / 600 / ink-1
 *   2. the actions              one primary CTA, the rest outline / ghost
 *   3. the eyebrow + meta chips 11px / ink-3, mono for counters
 * The eye lands on the title, then the primary action, and only then reads the
 * supporting counters — the inverse of a header where everything is a chip.
 */
export interface ProjectChrome {
  stats?: ReactNode
  controls?: ReactNode
  error?: string
  projectName?: string
}

export const ProjectChromeContext = createContext<ProjectChrome | null>(null)

/** Instance-wide header badge injected by the shell (for example 有新版本).
 * A product adapter supplies the node; Page only reserves a fixed slot so the
 * one-line header height never depends on update state. */
export const GlobalChromeContext = createContext<ReactNode>(null)

/** Page-level tab strips are supplied by the shell/group but rendered by Page,
 *  directly under the header and outside the scrolling body. That keeps them
 *  visible while long panels (rules, queries, evidence) scroll. */
export const PageTabsContext = createContext<ReactNode>(null)

/** The one header height for the whole site: the tallest row a header may hold
 *  (`--zrcin-control-sm`) plus the two 14px paddings and the 1px border, so
 *  every page — and the skeleton that stands in for it — lands on the same
 *  frame and switching views never moves the banner. From `lg` (1024px, the
 *  desktop rail layout) up, the row is `flex-nowrap` and every yieldable slot
 *  truncates or folds away instead, so the height never grows; only the mobile
 *  layout (<1024px) still lets the row wrap. */
export const pageHeaderMinHeight = 'min-h-[calc(var(--zrcin-control-sm,32px)+29px)]'

/** Plain text of a meta child, for the truncation title: when the squeezed row
 *  cuts an item short, the browser tooltip still carries its full content. */
function textOf(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (isValidElement(node)) return textOf((node.props as { children?: ReactNode }).children)
  if (Array.isArray(node)) return node.map(textOf).join('')
  return ''
}

/** Meta items at their leaf level: pages hand `<>…</>` fragments over, and the
 *  truncation wrapper must reach each span inside them — a fragment is one
 *  opaque child to Children utilities, so it is unwrapped here by type. */
function flattenMeta(nodes: ReactNode): ReactNode[] {
  const out: ReactNode[] = []
  Children.forEach(nodes, (child) => {
    if (isValidElement(child) && child.type === Fragment) {
      out.push(...flattenMeta((child.props as { children?: ReactNode }).children))
    } else {
      out.push(child)
    }
  })
  return out
}

/** 全站唯一的主题入口：放在页头右侧，两个 shell 的每个页面都带着它。
 *  ThemeProvider 负责持久化、`.dark` class 与 `data-series`；这里提供两个轴：
 *  明/暗底色，以及十套系列配色（来自大屏原型）。系列只换强调色身份，明暗两套
 *  各自成对，所以任意组合都成立。 */
function ThemeMenu() {
  const { isDark, series, setTheme, setSeries } = useTheme()
  const [open, setOpen] = useState(false)
  const wrap = useRef<HTMLDivElement>(null)
  const menuID = useId()
  const current = SERIES.find((s) => s.id === series) ?? SERIES[5]
  const label = `主题：${isDark ? '暗色' : '亮色'} · ${current.code} ${current.name} ${current.label}`

  // 点击面板外或按 Esc 关闭：这是一个设置浮层，开着不关会挡住页头下面的内容。
  useEffect(() => {
    if (!open) return
    const onDown = (event: MouseEvent) => {
      if (!wrap.current?.contains(event.target as Node)) setOpen(false)
    }
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  return (
    <div ref={wrap} className="relative shrink-0">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-label={label}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? menuID : undefined}
        data-testid="theme-toggle"
        className={cn(
          buttonVariants({ variant: 'outline', size: 'icon-sm' }),
          'border-hairline text-ink-3 hover:border-ink-3/50 hover:bg-transparent hover:text-ink',
        )}
      >
        <Palette className="size-4" aria-hidden="true" />
      </button>
      {open && (
        <div
          id={menuID}
          role="dialog"
          aria-label="主题与系列"
          data-testid="theme-menu"
          className="absolute right-0 top-full z-50 mt-2 w-64 rounded-xl border border-hairline bg-popover p-2 text-popover-foreground shadow-soft"
        >
          <div className="flex gap-1 rounded-lg bg-surface-2 p-1" role="group" aria-label="明暗">
            {([
              { id: 'light', name: '亮色', Icon: Sun },
              { id: 'dark', name: '暗色', Icon: Moon },
            ] as const).map(({ id, name, Icon }) => {
              const active = isDark === (id === 'dark')
              return (
                <button
                  key={id}
                  type="button"
                  aria-label={name}
                  aria-pressed={active}
                  data-testid={`theme-mode-${id}`}
                  onClick={() => setTheme(id)}
                  className={cn(
                    'flex flex-1 items-center justify-center gap-1.5 rounded-md px-2 py-1 text-caption',
                    active ? 'bg-card text-ink shadow-soft' : 'text-ink-3 hover:text-ink',
                  )}
                >
                  <Icon className="size-3.5" aria-hidden="true" />
                </button>
              )
            })}
          </div>
          <div className="px-1.5 pt-2.5 pb-1 text-eyebrow text-ink-3">SERIES</div>
          <div className="grid gap-0.5" role="group" aria-label="系列">
            {SERIES.map((s) => {
              const active = s.id === series
              return (
                <button
                  key={s.id}
                  type="button"
                  aria-label={`系列 ${s.code} ${s.name} ${s.label}`}
                  aria-pressed={active}
                  data-testid={`series-${s.id}`}
                  onClick={() => setSeries(s.id)}
                  className={cn(
                    'flex w-full items-center gap-2 rounded-md px-1.5 py-1 text-left text-caption',
                    active ? 'bg-surface-2 text-ink' : 'text-ink-2 hover:bg-surface-2 hover:text-ink',
                  )}
                >
                  <span aria-hidden="true" className="zrcin-series-dot" data-series={s.id} />
                  <span className="truncate">
                    <span className="font-mono text-meta text-ink-3">{s.code}</span> {s.name}
                  </span>
                  {active && <Check className="ml-auto size-3.5 shrink-0" aria-hidden="true" />}
                </button>
              )
            })}
          </div>
        </div>
      )}
    </div>
  )
}

interface PageProps {
  title: string
  /** The project's live stance, in the one slot that never moves: immediately
   *  after the page name. It answers "is this thing alive" on every page, so it
   *  must not sit among the reference counters that change once a session. */
  status?: ReactNode
  /** Reference only: snapshot time, layout mode, token totals. One quiet line
   *  beside the actions — never a second row under the title. */
  meta?: ReactNode
  actions?: ReactNode
  /** Page-level tab strip, rendered immediately below the header and outside
   *  the scroll body. Groups may provide it through `PageTabsContext` instead. */
  tabs?: ReactNode
  children: ReactNode
  /** Views that manage their own scrolling (split panes) pass false. */
  scroll?: boolean
  className?: string
}

/** The frame every view sits in: one header row, then a body that owns the scroll. */
export function Page({ title, status, meta, actions, tabs, children, scroll = true, className }: PageProps) {
  const chrome = useContext(ProjectChromeContext)
  const globalBadge = useContext(GlobalChromeContext)
  const contextTabs = useContext(PageTabsContext)
  const tabStrip = tabs ?? contextTabs
  // The reading position survives leaving and re-entering a view (docs/34 §2).
  // A page that owns its own panes (`scroll={false}`) opts out by not attaching
  // the ref — the hook is still mounted, so hooks never become conditional.
  const scrollRef = useScrollMemory<HTMLDivElement>()
  const headingID = useId()
  const hasTopRow = Boolean(chrome?.controls || actions)
  const hasMetaRow = Boolean(chrome?.stats || meta)
  return (
    // The page body is the app's one <main> landmark, and the shell's skip link
    // targets it by id. `tabIndex={-1}` lets the skip link move focus here
    // without adding a tab stop of its own.
    <main
      id="zrcin-main"
      tabIndex={-1}
      aria-labelledby={headingID}
      className="zrcin-view-enter flex h-full min-h-0 min-w-0 flex-col focus:outline-none"
    >
      {/* One row, ordered by how often the eye needs it: where this is (11px
          project name, 20px page name), the live stance (the one chip that
          never moves), then reference (snapshot / layout / tokens) and finally
          the actions. From lg up the row is nowrap — the height floor
          (pageHeaderMinHeight) is then also the exact height, because nothing
          can wrap; the yieldable slots give way in the order documented below. */}
      {/* 浮置页头：与内容卡片共用外壳给的那条边（根壳 p-3 + gap-3），页头
          自己不写左右外边距——会话页的工作面就落在这一条边上，页头与它重合
          才不会比内容多缩进一截。ring 是阴影不占布局高度，布局高度仍只由
          pageHeaderMinHeight 决定；顶部留白由根壳的 p-3 提供，这里不加 mt。 */}
      <header className={cn('zrcin-page-header flex shrink-0 flex-wrap items-center gap-x-6 gap-y-2 rounded-xl px-4 py-3.5 shadow-soft ring-1 ring-hairline lg:flex-nowrap lg:gap-x-2', pageHeaderMinHeight)}>
        {/* A floor on the name column below lg: without it the right-hand
            counters and actions (533px wide) keep their place and squeeze this
            column to 35px at 640, which printed the project name as 「应用…」.
            With the floor the header wraps instead — which is the mobile
            behavior. From lg the column sizes to its content (basis-auto) and
            shrinks only after the meta row has given up (the right column
            carries a 10× shrink weight), so the yield order below is what
            flexbox actually executes: meta first, then the eyebrow, and the
            grid's min-content floor — slash + title + stance — never. */}
        <div className="min-w-[9rem] flex-1 lg:min-w-[auto] lg:basis-auto">
          {/* Yield order inside the name column (first yields first): the
              eyebrow project name truncates (full name in its title), the
              title never does — whitespace-nowrap keeps the h1 at its full
              text width and its track is plain `auto`, so the grid floor
              protects it. The stance chip is shrink-0 for the same reason:
              CJK labels have a one-character min-content, so without it
              「运行中」 would stack vertically when the row is squeezed. */}
          {/* justify-start keeps the tracks at their content sizes when the
              column has slack (auto-max tracks would otherwise stretch and
              push the title away from the eyebrow); under squeeze only the
              eyebrow track shrinks, down to zero. The fourth track is the
              shell's badge slot: a fourth uncovered child would land on an
              implicit second row at lg and grow the header. */}
          <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 lg:grid lg:grid-cols-[minmax(0,auto)_auto_max-content_max-content] lg:justify-start lg:gap-x-2">
            <span className="zrcin-eyebrow min-w-0 max-w-[16rem] truncate text-ink-3" title={chrome ? (chrome.projectName || '项目工作区') : undefined}>
              {chrome ? (chrome.projectName || '项目工作区') : '全局控制台'}
            </span>
            {/* The separator belongs to the page name, not to the row: bound
                together they wrap as one unit, so a narrow header never spends
                a whole line on a slash that carries no information. */}
            <span className="inline-flex shrink-0 items-center gap-x-2.5 lg:gap-x-1.5">
              <span aria-hidden="true" className="text-ink-3/45">/</span>
              <h1 id={headingID} className="min-w-0 break-words text-h2 font-semibold tracking-tight text-ink lg:whitespace-nowrap min-[2200px]:text-h1">{title}</h1>
            </span>
            {status && (
              <span className="flex shrink-0 items-center">{status}</span>
            )}
            {globalBadge && (
              <span className="flex shrink-0 items-center" data-testid="global-header-badge">{globalBadge}</span>
            )}
          </div>
        </div>
        {/* The yield order is written as sibling flex weights, so flexbox
            executes it directly (nesting these in one right-hand column made
            the column's own min-content lie about who could still yield):
              1. the page meta — present at every desktop width (there is no
                 breakpoint that hides it: room it fits, it shows), carrying a
                 10× shrink weight and a zero floor from lg up, so it gives up
                 everything first, item by item (ellipsis, full text in the
                 title);
              2. the board counters — BoardCounters folds itself into a
                 dropdown below xl and keeps only 「在跑 N」; both forms are
                 shrink-0, so squeezing never squashes them, it flips them at
                 the breakpoint;
              3. the wide pause badges in controls truncate (their full text
                 is already in a title);
              4. the eyebrow project name — the name column shrinks only after
                 meta has given up (shrink 1 vs 10) and floors at its grid's
                 min-content;
            The title and the actions never yield: buttons carry
            whitespace-nowrap inside a shrink-0 group. */}
        {chrome?.stats}
        {hasMetaRow && (
          <div
            data-testid="page-meta-row"
            // One non-wrapping line from lg up that squeezes item by item —
            // each wrapper carries the ellipsis (text-overflow does not cross
            // flex items) and the complete text of the item it wraps, read
            // back out of the node. Below lg the row simply wraps, as the
            // mobile layout always did.
            className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-meta leading-4 lg:flex-nowrap lg:shrink-[10]"
          >
            {flattenMeta(meta).map((child, index) => {
              const text = textOf(child)
              return (
                <span className="min-w-0 truncate" title={text || undefined} key={index}>
                  {child}
                </span>
              )
            })}
          </div>
        )}
        {/* No min-w-0 here on purpose: the group's min-content is its buttons'
            full width (they never shrink), so once the meta row has given up
            everything and the name column has reached its floor, the header
            genuinely has no room left. */}
        <div className="flex flex-wrap items-center gap-2.5 lg:flex-nowrap lg:shrink-0 lg:gap-2">
          {hasTopRow && (
            <>
              {chrome?.controls}
              {actions}
            </>
          )}
          <ThemeMenu />
          <a
            href="/logout"
            aria-label="退出登录"
            title="退出登录"
            // The quietest control in the header: hairline border, ink-3 icon,
            // and it only brightens on hover — the variant's louder outline
            // colors are overridden here. The size stays icon-sm so the height
            // still reads the control token like every other header control.
            className={cn(
              buttonVariants({ variant: 'outline', size: 'icon-sm' }),
              'shrink-0 border-hairline text-ink-3 hover:border-ink-3/50 hover:bg-transparent hover:text-ink',
            )}
          >
            <LogOut className="size-4" aria-hidden="true" />
          </a>
        </div>

      </header>
      {tabStrip && (
        <div className="shrink-0 pt-3" data-testid="page-tabs">
          {tabStrip}
        </div>
      )}
      {chrome?.error && (
        <div className="shrink-0 pt-4" role="alert">
          <Callout tone="destructive">{chrome.error}</Callout>
        </div>
      )}
      <div
        ref={scroll ? scrollRef : null}
        // Stable handle for the acceptance scripts that check scroll memory
        // (docs/34 §2): only the page body that actually owns the scroll.
        data-testid={scroll ? 'page-scroll' : undefined}
        className={cn(
          'min-h-0 min-w-0 flex-1',
          scroll ? 'zrcin-scroll overflow-y-auto pt-3' : 'overflow-hidden',
          className,
        )}
      >
        {children}
      </div>
    </main>
  )
}

/**
 * A titled block inside a page. Cards stay flat: one hairline border and a
 * card tint carry the structure — no nesting of "card inside card inside card",
 * and no drop shadow stacked under a tinted header.
 *
 * Extra `<section>` attributes (`data-testid`, `aria-*`, `id`) pass through, so
 * a page that needs a stable test hook for its card can use the real card
 * component instead of hand-rolling a `zrcin-panel` section.
 */
export function Panel({
  title,
  extra,
  children,
  className,
  bodyClassName,
  ...rest
}: {
  title?: ReactNode
  extra?: ReactNode
  children: ReactNode
  className?: string
  bodyClassName?: string
} & Omit<React.HTMLAttributes<HTMLElement>, 'title' | 'children'>) {
  return (
    // 列向 flex 让面板能填满网格/弹性行给出的高度：同排卡片等高时，内容区吃掉
    // 多出来的空间，页脚用 mt-auto 贴底，卡片的上下边才落在同一条线上。面板在
    // 自适应高度的容器里仍是内容高度，flex-1 不起作用。
    <section {...rest} className={cn('zrcin-panel flex min-w-0 flex-col rounded-xl', className)}>
      {(title || extra) && (
        <header className="zrcin-panel-header flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
          <div className="zrcin-section-title min-w-0">{title}</div>
          <div className="ml-auto flex items-center gap-2">{extra}</div>
        </header>
      )}
      <div className={cn('min-h-0 flex-1 p-4', bodyClassName)}>{children}</div>
    </section>
  )
}
