import { Children, Fragment, createContext, isValidElement, useContext, useId, type ReactNode } from 'react'
import { LogOut, Moon, Sun } from 'lucide-react'
import { cn, useTheme } from '@cyber/theme'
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

export const pageGutter = 'px-3.5 sm:px-6 lg:px-8 min-[2200px]:px-10'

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

/** 全站唯一的主题开关：放在页头右侧，两个 shell 的每个页面都带着它。
 *  ThemeProvider 负责持久化与 `.dark` class，这里只说明「下一步切到哪」。 */
function ThemeToggle() {
  const { isDark, toggle } = useTheme()
  const label = isDark ? '切换到亮色' : '切换到暗色'
  return (
    <button
      type="button"
      onClick={toggle}
      aria-label={label}
      title={label}
      data-testid="theme-toggle"
      className={cn(
        buttonVariants({ variant: 'outline', size: 'icon-sm' }),
        'shrink-0 border-hairline text-ink-3 hover:border-ink-3/50 hover:bg-transparent hover:text-ink',
      )}
    >
      {isDark ? <Sun className="size-4" aria-hidden="true" /> : <Moon className="size-4" aria-hidden="true" />}
    </button>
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
  children: ReactNode
  /** Views that manage their own scrolling (split panes) pass false. */
  scroll?: boolean
  className?: string
}

/** The frame every view sits in: one header row, then a body that owns the scroll. */
export function Page({ title, status, meta, actions, children, scroll = true, className }: PageProps) {
  const chrome = useContext(ProjectChromeContext)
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
      className="flex h-full min-h-0 min-w-0 flex-col focus:outline-none"
    >
      {/* One row, ordered by how often the eye needs it: where this is (11px
          project name, 20px page name), the live stance (the one chip that
          never moves), then reference (snapshot / layout / tokens) and finally
          the actions. From lg up the row is nowrap — the height floor
          (pageHeaderMinHeight) is then also the exact height, because nothing
          can wrap; the yieldable slots give way in the order documented below. */}
      {/* 浮置页头：与内容卡片共用 pageGutter 的左右边（mx 与 body 的 px 同值），
          自身是一张圆角卡片。用 ring 而不是 border 画边，布局高度仍只由
          pageHeaderMinHeight 决定；根壳的 p-3 已给四周留白，这里不再加 mt。 */}
      <header className={cn('zrcin-page-header mx-3.5 flex shrink-0 flex-wrap items-center gap-x-6 gap-y-2 rounded-xl px-4 py-3.5 shadow-soft ring-1 ring-hairline sm:mx-6 lg:mx-8 lg:flex-nowrap lg:gap-x-2 min-[2200px]:mx-10', pageHeaderMinHeight)}>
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
              eyebrow track shrinks, down to zero. */}
          <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 lg:grid lg:grid-cols-[minmax(0,auto)_auto_max-content] lg:justify-start lg:gap-x-2">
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
          <ThemeToggle />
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
      {chrome?.error && (
        <div className={cn('shrink-0 pt-4', pageGutter)} role="alert">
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
          scroll ? cn('overflow-y-auto py-4 sm:py-5 min-[2200px]:py-6', pageGutter) : 'overflow-hidden',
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
    <section {...rest} className={cn('zrcin-panel min-w-0 rounded-xl', className)}>
      {(title || extra) && (
        <header className="zrcin-panel-header flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
          <div className="zrcin-section-title min-w-0">{title}</div>
          <div className="ml-auto flex items-center gap-2">{extra}</div>
        </header>
      )}
      <div className={cn('p-4', bodyClassName)}>{children}</div>
    </section>
  )
}
