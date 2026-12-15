// The project shell (T1, docs/34 §1/§2): rail + merged view routing + project
// chrome + selection/hash deep link + the create-intent dialog. The 图谱 page
// body itself lives in components/graph/GraphPanel.tsx.
//
// Routing is the URL: `?view=<group>&tab=<tab>[&run=…][&intent=…]`. The old
// one-view-per-page ids (`?view=workers`, `?view=focus`, `?view=traffic` …) are
// aliases and still resolve; the shell normalizes them with `replaceState` so a
// bookmark keeps working but the address bar shows the merged form.
//
// Jumping away and coming back (docs/34 §2): leaving a view records its
// `{ tab, search, hash }` in view-memory; a rail click restores the remembered
// tab/record/graph selection, while explicit deep-link parameters always win.
// Browser Back needs no memory — the history entry already carries its URL.
//
// The ledger snapshot stays here on purpose: `useGraphSnapshot(graphActive,
// current)` must keep its data when the operator visits another panel and comes
// back (T2's contract), which only the always-mounted shell can do. GraphPanel
// receives it as a prop and owns every graph-local poll (runs / changes).

import { Suspense, lazy, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import {
  Activity,
  BookMarked,
  Boxes,
  BrainCircuit,
  FileText,
  FolderCog,
  Globe,
  LayoutDashboard,
  Paperclip,
  Pause,
  Play,
  Plus,
  Radar,
  ScrollText,
  Server,
  Target,
  Waypoints,
} from 'lucide-react'
import {
  Badge,
  Button,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  useConfirm,
} from '@cyber/ui'
import { BoardCounters } from '@/components/BoardCounters'
import { ConsoleRail } from '@/components/ConsoleRail'
import { FreshnessPill } from '@/components/FreshnessPill'
import { LlmRouteSwitcher } from '@/components/LlmRouteSwitcher'
import { AppendGoalDialog } from '@/components/AppendGoalDialog'
import { CreateIntentDialog } from '@/components/CreateIntentDialog'
import { SealGoalDialog, type SealGoalRef } from '@/components/SealGoalDialog'
import { ProjectChromeContext, PageTabsContext } from '@/components/Page'
import { PageSkeleton } from '@/components/PageSkeleton'
import { ProjectDock } from '@/components/ProjectDock'
import { SideNav } from '@/components/SideNav'
import { TabBar, type TabItem } from '@/components/TabBar'
import type { CommanderTab } from '@/views/CommanderView'
import type { DocsTab } from '@/views/DocsHub'
import type { EvidenceTab } from '@/views/EvidenceHub'
import type { RuntimeTab } from '@/views/ExecutionEnv'
import { api, gotoProject, projectID } from '@/lib/api'
import { projectCloseoutGoal, projectPauseState } from '@/lib/project-controls'
import { inboxBadge } from '@/lib/inbox-summary'
import { useGraphSnapshot } from '@/lib/graph-data'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { decodeLocationPart, locationPath, navigate } from '@/lib/navigation'
import { pageTitle } from '@/lib/page-title'
import { createPrefetchRegistry } from '@/lib/prefetch'
import type { BoardResponse, ProjectInfo } from '@/lib/types'
import { runWindowBadgeText } from '@/lib/run-window'
import { readViewMemory, writeViewMemory } from '@/lib/view-memory'

// ---------------------------------------------------------------------------
// Lazy chunks. One loader per rail item, used twice: `lazy` renders it and the
// rail's hover prefetch starts the download early. Keeping a single definition
// means the chunk a hover warms is always the chunk the panel imports. The
// merged groups load their TabBar + all child panels as one chunk (T2).
// ---------------------------------------------------------------------------
const PANEL_LOADERS = {
  overview: () => import('@/views/Overview').then((m) => ({ default: m.Overview })),
  graph: () => import('@/components/graph/GraphPanel').then((m) => ({ default: m.GraphPanel })),
  situation: () => import('@/views/Situation').then((m) => ({ default: m.Situation })),
  docs: () => import('@/views/DocsHub').then((m) => ({ default: m.DocsHub })),
  runs: () => import('@/console/ConsoleView').then((m) => ({ default: m.ConsoleView })),
  evidence: () => import('@/views/EvidenceHub').then((m) => ({ default: m.EvidenceHub })),
  assets: () => import('@/views/AssetsGraph').then((m) => ({ default: m.AssetsGraph })),
  playbooks: () => import('@/views/Playbooks').then((m) => ({ default: m.Playbooks })),
  reports: () => import('@/views/Reports').then((m) => ({ default: m.Reports })),
  commander: () => import('@/views/CommanderView').then((m) => ({ default: m.CommanderView })),
  runtime: () => import('@/views/ExecutionEnv').then((m) => ({ default: m.ExecutionEnv })),
  settings: () => import('@/views/ProjectSettings').then((m) => ({ default: m.ProjectSettings })),
}

type PanelID = keyof typeof PANEL_LOADERS

// Module scope on purpose: the registry must survive re-renders so a second
// hover on the same row does not start a second download.
const prefetchRegistry = createPrefetchRegistry()
for (const id of Object.keys(PANEL_LOADERS) as PanelID[]) {
  prefetchRegistry.register(id, PANEL_LOADERS[id])
}

const Overview = lazy(PANEL_LOADERS.overview)
const GraphPanel = lazy(PANEL_LOADERS.graph)
const Situation = lazy(PANEL_LOADERS.situation)
const DocsHub = lazy(PANEL_LOADERS.docs)
const ConsoleView = lazy(PANEL_LOADERS.runs)
const EvidenceHub = lazy(PANEL_LOADERS.evidence)
const AssetsGraph = lazy(PANEL_LOADERS.assets)
const Playbooks = lazy(PANEL_LOADERS.playbooks)
const Reports = lazy(PANEL_LOADERS.reports)
const CommanderView = lazy(PANEL_LOADERS.commander)
const ExecutionEnv = lazy(PANEL_LOADERS.runtime)
const ProjectSettings = lazy(PANEL_LOADERS.settings)

// ---------------------------------------------------------------------------
// Navigation model: 11 rail rows in three bands (no captions). Four of them are
// merged pages whose tabs live in `?tab=` (项目文档/证据/决策/执行环境); 运行态势 is
// a full-screen skin of the same board, reachable by URL and from the overview.
// ---------------------------------------------------------------------------
const NAV = [
  { id: 'overview', label: '概览', icon: LayoutDashboard },
  { id: 'graph', label: '图谱', icon: Waypoints },
  { id: 'runs', label: '会话', icon: Activity },
  { id: 'docs', label: '项目文档', icon: ScrollText },
  { id: 'assets', label: '资产', icon: Boxes },
  { id: 'evidence', label: '证据', icon: Paperclip },
  { id: 'playbooks', label: '战场知识', icon: BookMarked },
  { id: 'reports', label: '报告', icon: FileText },
  { id: 'commander', label: '决策', icon: BrainCircuit },
  { id: 'runtime', label: '执行环境', icon: Server },
  { id: 'settings', label: '项目设置', icon: FolderCog },
  // 运行态势是同一块 board 的大屏皮肤，已收进概览页的第二个 tab（`?view=overview
  // &tab=situation`）：不占侧栏一格，旧 `?view=situation` 由别名归一到该 tab，
  // 概览/图谱页头的「更多」跳转与全屏模式都不变。
] as const

type ViewID = (typeof NAV)[number]['id']

// Three bands without captions: the groups still order the rail, and a hairline
// is cheaper than a label the operator has to read before every click.
const NAV_GROUPS: readonly (readonly ViewID[])[] = [
  ['overview', 'graph', 'runs', 'docs'],
  ['assets', 'evidence', 'playbooks', 'reports'],
  ['commander', 'runtime', 'settings'],
]

const GROUP_IDS = ['overview', 'docs', 'runtime', 'commander', 'evidence'] as const
type GroupID = (typeof GROUP_IDS)[number]

// The tab unions come from the containers T2 owns: importing them (type-only,
// erased at build time) makes a renamed tab a compile error here instead of a
// dead link at runtime. 概览的两个 tab 只在本壳内使用（概览 / 运行态势）。
type OverviewTab = 'overview' | 'situation'
type TabID = OverviewTab | DocsTab | RuntimeTab | CommanderTab | EvidenceTab

const OVERVIEW_TABS = ['overview', 'situation'] as const satisfies readonly OverviewTab[]
const DOCS_TABS = ['docs', 'access'] as const satisfies readonly DocsTab[]
const RUNTIME_TABS = ['sessions', 'terminal', 'repl', 'calls', 'scans', 'tunnel', 'executors'] as const satisfies readonly RuntimeTab[]
const COMMANDER_TABS = ['decisions', 'inbox', 'memory'] as const satisfies readonly CommanderTab[]
const EVIDENCE_TABS = ['evidence', 'facts', 'traffic', 'vulns'] as const satisfies readonly EvidenceTab[]

const GROUP_TABS: Record<GroupID, { tabs: readonly TabID[]; default: TabID }> = {
  overview: { tabs: OVERVIEW_TABS, default: 'overview' },
  docs: { tabs: DOCS_TABS, default: 'docs' },
  runtime: { tabs: RUNTIME_TABS, default: 'executors' },
  commander: { tabs: COMMANDER_TABS, default: 'decisions' },
  evidence: { tabs: EVIDENCE_TABS, default: 'evidence' },
}

const OVERVIEW_TAB_ITEMS: readonly TabItem<OverviewTab>[] = [
  { id: 'overview', label: '概览' },
  { id: 'situation', label: '运行态势' },
]

// Old `?view=` ids → merged group + tab (docs/34 §1.1). Plain pages map to
// themselves, so this table is also the single list of accepted view ids.
const VIEW_ALIASES: Record<string, { view: ViewID; tab?: TabID }> = {
  overview: { view: 'overview' },
  graph: { view: 'graph' },
  // 运行态势成了概览页的第二个 tab：旧深链接与页头「更多」的跳转都落在这里。
  situation: { view: 'overview', tab: 'situation' },
  // 状态/通信 retired into the console conversation surface (docs/04 M3).
  state: { view: 'runs' },
  focus: { view: 'runs' },
  messages: { view: 'runs' },
  // 旧 `?view=inbox` 是操作员收件箱，现在由决策页「待你处理」tab 承载。
  inbox: { view: 'commander', tab: 'inbox' },
  docs: { view: 'docs' },
  runs: { view: 'runs' },
  workers: { view: 'runs' },
  actions: { view: 'runs' },
  // 访问与交接是项目文档的一组材料（授权、账号、交接），旧书签归到该页的 tab。
  access: { view: 'docs', tab: 'access' },
  evidence: { view: 'evidence' },
  facts: { view: 'evidence', tab: 'facts' },
  traffic: { view: 'evidence', tab: 'traffic' },
  // 漏洞是证据的结论面，旧 ?view=vulns 落到证据页的漏洞 tab。
  vulns: { view: 'evidence', tab: 'vulns' },
  // 资产已升为一级页；旧书签 ?view=evidence&tab=assets 归到资产页。
  assets: { view: 'assets' },
  // 执行器是运行环境里唯一的机器列表；旧 ?view=executors 与 ?view=nodes
  // 都落到同一个 tab（节点这个说法只留图谱拓扑）。
  executors: { view: 'runtime', tab: 'executors' },
  playbooks: { view: 'playbooks' },
  reports: { view: 'reports' },
  commander: { view: 'commander' },
  decisions: { view: 'commander', tab: 'decisions' },
  memory: { view: 'commander', tab: 'memory' },
  runtime: { view: 'runtime' },
  nodes: { view: 'runtime', tab: 'executors' },
  terminal: { view: 'runtime', tab: 'terminal' },
  repl: { view: 'runtime', tab: 'repl' },
  // 工具目录已升为实例级（应用目录 → 工具），执行环境只保留本项目的工具调用。
  // 旧 `?view=toolbox` 与 `?view=runtime&tab=toolbox` 整页跳到应用目录；同壳
  // 的 navigate 换不到全局壳，留在原地会落到默认 tab。
  toolbox: { view: 'runtime', tab: 'calls' },
  settings: { view: 'settings' },
}

// Record params name a row inside one view. They belong to the view that renders
// them, so switching away must not leave a stale pointer behind, and switching
// back may restore it from memory.
//
// `id`, `goal` and `fact` are the records that had no address of their own: an
// authorization request (Access), a stale goal receipt (状态) and one fact's
// claim/review/evidence panel (图谱). All are the same param-on-existing-view
// pattern as `run`/`intent` — no new route.
const RECORD_KEYS = ['run', 'run_group', 'intent', 'vuln', 'call', 'session', 'id', 'goal', 'fact', 'report', 'participant'] as const
type RecordKey = (typeof RECORD_KEYS)[number]

const RECORD_OWNERS: Record<RecordKey, ViewID> = {
  run: 'runs',
  run_group: 'runs',
  intent: 'runs',
  vuln: 'evidence',
  // One exact call to point at, and the session that owns it when the run id is
  // not known yet (an approval names its session, not its run).
  call: 'runs',
  session: 'runs',
  // One authorization request, opened on the tab that owns access decisions.
  id: 'docs',
  // One goal's receipt, opened on the console (its rounds carry the goals).
  goal: 'runs',
  // One fact's claim version, reviews and original evidence, opened on the map.
  fact: 'graph',
  // One report's preview sheet, opened on the 报告 page. It is the return point
  // of the trace: leaving a report for its fact keeps this param on the history
  // entry, so Back reopens the same report instead of the bare list.
  report: 'reports',
  participant: 'runs',
}

/** `#new` opens the create-intent dialog; it is not a node selection. */
const DIALOG_HASH = '#new'

interface ViewMemory {
  tab?: TabID
  search?: string
  hash?: string
}

interface ViewTarget {
  view: ViewID
  tab?: TabID
}

function isGroup(view: ViewID): view is GroupID {
  return (GROUP_IDS as readonly string[]).includes(view)
}

function validTab(view: ViewID, tab: string | null | undefined): TabID | undefined {
  if (!tab || !isGroup(view)) return undefined
  return GROUP_TABS[view].tabs.includes(tab as TabID) ? (tab as TabID) : undefined
}

function resolveView(raw: string | null | undefined): ViewTarget | null {
  if (!raw) return null
  return VIEW_ALIASES[raw] ?? null
}

function ownsRecord(view: ViewID, key: RecordKey): boolean {
  return RECORD_OWNERS[key] === view
}

function restorableHash(hash: string | undefined): string {
  if (!hash || hash === '#' || hash === DIALOG_HASH) return ''
  return hash
}

/** Canonical URL: `view` first, `tab` only for merged groups, everything else kept. */
function buildViewURL(view: ViewID, tab: TabID | '', params: URLSearchParams, hash: string): string {
  const next = new URLSearchParams()
  next.set('view', view)
  if (tab) next.set('tab', tab)
  params.forEach((value, key) => {
    if (key === 'view' || key === 'tab') return
    next.append(key, value)
  })
  const search = next.toString()
  return `${window.location.pathname}${search ? `?${search}` : ''}${hash}`
}

interface ViewRoute {
  view: ViewID
  tab: TabID | ''
  params: URLSearchParams
  search: string
  hash: string
  /** The canonical form of the URL this route describes. */
  canonical: string
}

/** Resolve the URL into the view the shell renders (alias + memory aware). */
function resolveRoute(location: URL, scope: string): ViewRoute {
  const params = new URLSearchParams(location.search)
  // `?vuln=<id>` alone still lands on the vulnerability library, otherwise a
  // shared detail link would stop on the overview page that never renders it.
  const raw = params.get('view') ?? (params.get('vuln') ? 'vulns' : '')
  const base = resolveView(raw) ?? { view: 'overview' as ViewID }
  const resolved = base.view
  // Explicit `?tab=` (or the alias's own tab) beats memory; memory beats the
  // group's default (docs/34 §1.1).
  const tab: TabID | '' = isGroup(resolved)
    ? (validTab(resolved, base.tab) ??
      validTab(resolved, params.get('tab')) ??
      validTab(resolved, readViewMemory<ViewMemory>(scope, resolved)?.tab) ??
      GROUP_TABS[resolved].default)
    : ''
  const hash = location.hash
  return {
    view: resolved,
    tab,
    params,
    search: location.search,
    hash,
    canonical: buildViewURL(resolved, tab, params, hash),
  }
}

interface Props {
  current: string
  projects: ProjectInfo[]
  board?: BoardResponse
  /** The shell's board poll. Pages render it and refresh through reload(); no
   *  panel polls /api/board on its own (that sent two requests per period). */
  boardState: AsyncState<BoardResponse>
  loadError?: string
  onRefresh: () => void
}

export function GraphView({ current, projects, board, boardState, onRefresh, loadError }: Props) {
  const confirm = useConfirm()
  const location = useConsoleLocation()
  const scope = `project:${current}`
  const route = useMemo(() => resolveRoute(location, scope), [location, scope])
  const view = route.view
  const tab = route.tab
  // 运行态势是概览页的第二 tab，不是独立视图：外壳的 dock / 侧栏与标题都按
  // 「概览里开着态势」判断。
  const situationActive = view === 'overview' && tab === 'situation'

  // The snapshot itself lives in the shell so leaving the map does not refetch
  // it; the map's own polls (runs / changes, and the 实时 reload) live in
  // GraphPanel and stop when the panel unmounts.
  const graphActive = view === 'graph'
  // The rail badge is the backend inbox summary, not a count of one category:
  // this one read (GET /api/operator-inbox) is the shell's only inbox poll and
  // feeds the badge, the overview card and the access page, so the numbers
  // cannot drift apart and one period is one request. When any category is
  // unknown — tool approval never asked, or the host unreachable — no exact
  // number is printed: 未查询 / 不可用 are answers too, and a badge reading 0
  // because nobody asked is a lie the operator acts on.
  const inbox = usePoll(api.operatorInbox, 6000)
  const badge = inboxBadge(inbox.data?.summary)
  const projectName = projects.find((p) => p.id === current)?.name
  const project = projects.find((p) => p.id === current)

  // Old bookmarks/aliases: rewrite the address bar to the merged form without
  // adding a history entry (docs/34 §2). Explicit record params and the graph
  // hash are preserved by the canonical builder; only `view`/`tab` change.
  //
  // 应用目录已升为实例级页面（`/g/?view=apps`）：MCP 服务器注册表按 scan 节点
  // 共享，挂在项目壳里等于同一份配置在 N 个项目各存一个入口。旧书签
  // `?view=apps` / `?view=applications` 整页跳过去——根路由只在挂载时读一次
  // 路径来选外壳，SPA 的 navigate 换不到全局壳，留在原地会落到概览。
  useEffect(() => {
    const legacy = route.params.get('view')
    if (legacy === 'apps' || legacy === 'applications') {
      window.location.replace('/g/?view=apps')
      return
    }
    // 工具目录按项目读取，应用目录在实例面：旧的工具与能力书签落到应用目录的
    // 工具 tab，并带上当前项目，否则那一页不知道读哪个项目的目录。
    if (legacy === 'toolbox' || (legacy === 'runtime' && route.params.get('tab') === 'toolbox')) {
      window.location.replace('/g/?view=apps&tab=tools&project=' + encodeURIComponent(projectID()))
      return
    }
    if (route.canonical !== locationPath()) navigate(route.canonical, true)
  }, [route])

  // Leaving a view records the tab, record params and graph selection, so a
  // rail click can put the operator back where they were (docs/34 §2). Tab
  // changes inside one group are not a leave.
  const previousRoute = useRef<ViewRoute | null>(null)
  useEffect(() => {
    const previous = previousRoute.current
    if (previous && previous.view !== route.view) {
      writeViewMemory<ViewMemory>(scope, previous.view, {
        tab: previous.tab || undefined,
        search: previous.search,
        hash: previous.hash,
      })
    }
    previousRoute.current = route
  }, [route, scope])

  // The tab names the engagement and the panel: several projects/panels open in
  // parallel are otherwise indistinguishable tabs. 概览的态势 tab 用大屏的名字，
  // 否则浏览器标签仍写「概览」。
  useEffect(() => {
    const label = situationActive ? '运行态势' : NAV.find((n) => n.id === view)?.label
    document.title = pageTitle([projectName, label])
  }, [projectName, view, situationActive])

  const hash = route.hash ? decodeLocationPart(route.hash.replace(/^#/, '')) : ''
  // A fact record is addressed by `?fact=`; the hash stays the map's own node /
  // edge picker. Both produce the same selection (`f:<id>`), so the panel does
  // not care which one arrived.
  const factParam = route.params.get('fact') ?? ''
  const fromURL = hash && hash !== 'new' ? hash : factParam ? `f:${factParam}` : ''
  const [creating, setCreating] = useState(hash === 'new')
  const [selected, setSelected] = useState<string | null>(fromURL || null)
  useEffect(() => {
    setSelected(hash && hash !== 'new' ? hash : factParam ? `f:${factParam}` : null)
    setCreating(hash === 'new')
  }, [hash, factParam])
  const [pausing, setPausing] = useState(false)
  // The explicit "append a goal and continue" action (not chat): see
  // internal/api/goal_continue.go. goalRefreshSeq lets the always-mounted
  // overview reload its own goals poll after a successful append.
  const [appendGoalOpen, setAppendGoalOpen] = useState(false)
  // The pause banner's "认可达成并收口" opens the same seal dialog the overview
  // goal card uses. It is separate from "append a new goal": sealing the open
  // goal does not create a second one and does not resume the project.
  const [sealGoal, setSealGoal] = useState<SealGoalRef | null>(null)
  const [goalRefreshSeq, setGoalRefreshSeq] = useState(0)
  const [actionError, setActionError] = useState('')
  // The runs poll lives in GraphPanel (it only feeds the map model); its error
  // is still part of the page chrome, so the panel reports it up.
  const [runsError, setRunsError] = useState<string>()
  // 运行态势的应用内全屏：页面上报状态，外壳据此外侧栏——全屏时侧栏不渲染，
  // 而不是被覆盖层挡住（覆盖层挡不住键盘焦点）。
  const [situationImmersive, setSituationImmersive] = useState(false)

  const graph = useGraphSnapshot(graphActive, current)

  // Every rail panel is a separate chunk. Hovering a row already starts its
  // download, but the first visit on a cold row (touch input, a fast click, a
  // freshly opened tab) still waited for the file before anything could render.
  // Once the shell has painted, warm the remaining chunks one at a time so the
  // first switch to each panel swaps content instead of showing a skeleton. The
  // files are small and served by the local control plane, and the delay keeps
  // the warm-up out of the first frame and off the initial requests.
  useEffect(() => {
    const ids = Object.keys(PANEL_LOADERS) as PanelID[]
    let index = 0
    let cancelled = false
    let timer: ReturnType<typeof setTimeout> | undefined
    const warm = () => {
      timer = undefined
      if (cancelled || index >= ids.length) return
      // A background tab keeps the queue: it resumes when the operator looks.
      if (document.visibilityState === 'hidden') {
        timer = setTimeout(warm, 1500)
        return
      }
      prefetchRegistry.prefetch(ids[index])
      index += 1
      timer = setTimeout(warm, 150)
    }
    timer = setTimeout(warm, 800)
    return () => {
      cancelled = true
      if (timer !== undefined) clearTimeout(timer)
    }
  }, [])

  /**
   * Selection is deep-linkable (the hash names the node) and it must be
   * instant: `navigate` commits synchronously, so this click updates React and
   * the URL in one task and the dock is painted on the next frame. The map
   * itself is untouched — the pin is an overlay, not a route change, so the
   * camera and the simulation never move.
   */
  function select(id: string | null) {
    setSelected(id)
    // A node pick replaces the fact record address: leaving `?fact=` beside a
    // hash would be two addresses for one selection.
    const params = new URLSearchParams(window.location.search)
    const hadFact = params.has('fact')
    if (hadFact) params.delete('fact')
    const search = hadFact ? (params.toString() ? `?${params.toString()}` : '') : window.location.search
    const next = id
      ? `${window.location.pathname}${search}#${encodeURIComponent(id)}`
      : `${window.location.pathname}${search}`
    navigate(next, true)
  }

  interface OpenViewOptions {
    /** Explicit tab (old alias or a tab click): wins over memory and default. */
    tab?: TabID
    /** Record params this navigation sets; `''` clears one. */
    params?: Partial<Record<RecordKey, string>>
    /** `''` clears the hash; `undefined` lets the graph memory decide. */
    hash?: string
    replace?: boolean
  }

  /**
   * Open a rail view. Precedence for the tab, the view's own record params and
   * the graph hash: explicit URL argument → view memory → group default. Only
   * the URL of the *current* view counts as explicit for the target (a stale
   * `?run=` from the page we are leaving must not follow us).
   */
  function openView(target: ViewID, options: OpenViewOptions = {}) {
    const group = isGroup(target)
    const memory = readViewMemory<ViewMemory>(scope, target)
    // Memory is for *returning* to a view. Staying inside it (re-clicking the
    // active rail row, switching its tabs) must read the live URL only, or an
    // old selection kept in memory would jump back in.
    const returning = route.view !== target

    const explicitTab = group
      ? (validTab(target, options.tab) ??
        (route.view === target ? validTab(target, route.tab) : undefined))
      : undefined
    const tab: TabID | '' = group
      ? (explicitTab ??
        (returning ? validTab(target, memory?.tab) : undefined) ??
        GROUP_TABS[target].default)
      : ''

    // Keep the operator's unrelated params (`case=` …); every record param is
    // rebuilt below from the target's point of view.
    const params = new URLSearchParams(window.location.search)
    for (const key of RECORD_KEYS) params.delete(key)

    const remembered = returning ? new URLSearchParams(memory?.search ?? '') : null
    for (const key of RECORD_KEYS) {
      if (!ownsRecord(target, key)) continue
      // `call`/`session` point at one exact approval for one visit. Returning to
      // the panel later must not re-open an approval the operator already read.
      // `fact` is the same: a report/premise link names one record to read now,
      // and a remembered `?fact=` would reopen it after the operator moved on.
      if (key === 'call' || key === 'session' || key === 'fact') continue
      // A link from the graph filters this visit. The communication rail still
      // opens the whole conversation when coming from another page.
      if (key === 'participant' && returning) continue
      const value = (route.view === target ? route.params.get(key) : null) ?? remembered?.get(key)
      if (value) params.set(key, value)
    }
    if (options.params) {
      for (const [key, value] of Object.entries(options.params) as [RecordKey, string | undefined][]) {
        if (!value) params.delete(key)
        else params.set(key, value)
      }
    }

    let hash = ''
    if (options.hash !== undefined) {
      // Explicit hashes are node ids (`f:<fact>`); the URL builder owns the `#`.
      // Callers may pass either the raw id or an already-prefixed hash.
      const raw = options.hash.replace(/^#/, '')
      hash = raw ? `#${encodeURIComponent(raw)}` : ''
    } else if (target === 'graph') {
      // Staying on / re-clicking the map keeps the selection in the URL; only a
      // return from another view pulls the remembered selection back.
      hash = returning ? restorableHash(memory?.hash) : route.hash
    }

    navigate(buildViewURL(target, tab, params, hash), options.replace ?? false)
  }

  /** Rail clicks and alias navigation: `?view` may be an old view id. */
  function selectView(next: string) {
    const target = resolveView(next)
    if (target) openView(target.view, { tab: target.tab })
  }

  /** Tab clicks inside a merged group: same view, new tab (push). */
  function selectTab(next: TabID) {
    if (!isGroup(view) || !GROUP_TABS[view].tabs.includes(next)) return
    // The tab is part of the URL, so this panel swap is one `navigate` call: the
    // URL and the React state commit together, and nothing animates the swap.
    openView(view, { tab: next })
  }

  /** Cross-page link: one direction on the console (`?intent=`). */
  function openIntent(intentID: string) {
    openView('runs', { params: { intent: intentID } })
  }

  /** Cross-page link: one run in the run ledger (`?run=`). */
  function openRun(runID: string) {
    // A specific run pins the history row; a remembered group key would point at
    // another group, so clear it explicitly.
    openView('runs', { params: { run: runID, run_group: undefined } })
  }

  function openParticipantConversation(participantID: string) {
    openView('runs', { params: { participant: participantID } })
  }

  /** Cross-page link: one authorization request on the access tab (`?id=`). */
  function openAuthorization(requestID: string) {
    openView('docs', { tab: 'access', params: { id: requestID } })
  }

  /** Cross-page link: one goal's receipt on the console (`?goal=`). */
  function openGoal(goalID: string) {
    openView('runs', { params: { goal: goalID } })
  }

  /** Cross-page link: one fact's claim version, reviews and evidence (`?fact=`). */
  function openFact(factID: string) {
    // The hash is cleared: `f:<id>` came from a previous map pick and would win
    // over the record param (`?fact=`) in the selection below.
    openView('graph', { params: { fact: factID }, hash: '' })
  }

  /** Selection is a graph affordance: select the node (`f:`/`s:`/edge id). */
  function openGraphNode(nodeID: string) {
    // One navigation, not two: `selectView()` + `select()` would emit two
    // history entries and re-render the rail for a change that is a single
    // view + hash.
    openView('graph', { hash: nodeID })
  }

  function refresh() {
    // Board/projects and the inbox are the shell's shared chrome, so they always
    // reload. The ledger is only pulled when the map is on screen: reopening 图谱
    // revalidates it immediately, so refreshing another panel does not download
    // it twice.
    if (graphActive) {
      graph.reload()
    }
    inbox.reload()
    onRefresh()
  }

  /** The whole-project switch: stop deciding *and* stop the executors. The
   *  canceled directions go back to pending, so resuming re-dispatches them. */
  async function toggleProject(resumeGoalID?: string) {
    if (!board) return
    const projectStopped = Boolean(board.project_paused || board.decider.paused)
    if (!projectStopped) {
      const ok = await confirm({
        title: '暂停项目',
        description:
          running > 0
            ? `正在跑的 ${running} 个 run 会被取消，已写出的证据保留。`
            : '恢复前不再决策。',
        confirmLabel: '暂停项目',
      })
      if (!ok) return
    }
    setPausing(true)
    try {
      if (projectStopped) await api.resumeProject(resumeGoalID)
      else await api.pauseProject()
      refresh()
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e))
    } finally {
      setPausing(false)
    }
  }

  function switchProject(id: string) {
    if (id !== current && projects.some(p => p.id === id)) gotoProject(id)
  }

  const running = board?.intents.running ?? 0

  const panel =
    view === 'overview' ? (
      <PageTabsContext.Provider value={<TabBar tabs={OVERVIEW_TAB_ITEMS} tab={tab as OverviewTab} onTab={selectTab} ariaLabel="概览" panelId="overview-panel" />}>
        <div
          id="overview-panel"
          role="tabpanel"
          aria-labelledby={`overview-panel-tab-${tab}`}
          className="isolate h-full min-h-0 min-w-0 overflow-hidden bg-background"
        >
          {tab === 'situation' ? (
            <Situation
              key={current}
              board={board}
              projectID={current}
              projectName={projectName}
              onImmersiveChange={setSituationImmersive}
            />
          ) : (
            <Overview
              current={current}
              projects={projects}
              board={board}
              onRefresh={refresh}
              onNavigate={selectView}
              onOpenNode={openGraphNode}
              onOpenRun={openRun}
              refreshGoalsSeq={goalRefreshSeq}
            />
          )}
        </div>
      </PageTabsContext.Provider>
    ) : view === 'assets' ? (
      <AssetsGraph />
    ) : view === 'evidence' ? (
      <EvidenceHub tab={tab as EvidenceTab} onTab={selectTab} projectID={current} />
    ) : view === 'runs' ? (
      <ConsoleView
        key={current}
        projectID={current}
        participantID={route.params.get('participant') ?? undefined}
        board={board}
        onBoardReload={boardState.reload}
        onOpenFact={openFact}
      />
    ) : view === 'docs' ? (
      <DocsHub tab={tab as DocsTab} onTab={selectTab} inbox={inbox} />
    ) : view === 'commander' ? (
      <CommanderView
        tab={tab as CommanderTab}
        onTab={selectTab}
        board={board}
        inbox={inbox}
        onNavigate={selectView}
        // A todo row opens the record it names, not just the page that hosts
        // records: `?intent=` is the direction's own detail, `?run=` its event
        // stream. The inbox keeps the view-level link for anything that has no
        // record URL.
        onOpenIntent={openIntent}
        onOpenRun={openRun}
        onOpenAuthorization={openAuthorization}
        onOpenGoal={openGoal}
        onLocateGuardrail={(target) =>
          // The run id is unknown at the click: an approval names its session.
          // The console resolves it and reports when the call is not there.
          openView('runs', { params: { run: undefined, session: target.sessionID, call: target.callID } })
        }
      />
    ) : view === 'playbooks' ? (
      <Playbooks />
    ) : view === 'reports' ? (
      <Reports onOpenFact={openFact} />
    ) : view === 'runtime' ? (
      <ExecutionEnv tab={tab as RuntimeTab} onTab={selectTab} />
    ) : view === 'settings' ? (
      <ProjectSettings current={current} />
    ) : null

  // One verdict for the buttons, from the backend action contract
  // (internal/api/project_actions.go): the resume handler checks the same
  // function, so a button that looks available and a request that comes back
  // 409 can no longer disagree. 「已收口」 is that verdict too — "paused and every
  // goal happens to be met" cannot tell a completion stand-by from a manual
  // pause, which is why the shell no longer derives it. The old derivation stays
  // only as the fallback for a board that predates the contract.
  const contract = board?.project_actions
  const resumeAction = contract?.actions.find((action) => action.id === 'resume')
  const pauseAction = contract?.actions.find((action) => action.id === 'pause')
  const paused = contract ? contract.state.paused : Boolean(board?.project_paused || board?.decider.paused)
  // Say why it is paused instead of leaving the operator to guess: a completed
  // goal, a provider failure, the operator's own pause, or a commander stop.
  const pauseReason = paused ? (contract?.state.reason ?? board?.decider.paused_reason ?? '') : ''
  const pauseKind = contract?.state.kind ?? board?.project_pause_kind ?? ''
  const finished = pauseKind === 'completion_standby' || pauseReason.includes('目标已完成')
  // The commander's stop request is a machine code, not prose: it must stay
  // visible in the banner and still be undone only by an explicit 「继续项目」.
  const currentGoal = board?.goals.open?.[0]
  const closeoutGoal = projectCloseoutGoal(board)
  const legacy = projectPauseState(board, finished)
  const commanderStoodBy =
    paused && Boolean(currentGoal) && (pauseKind ? pauseKind === 'commander_standby' : legacy.commanderStoodBy)
  const projectClosed = paused
    ? resumeAction
      ? resumeAction.reason_code === 'nothing_to_continue'
      : legacy.projectClosed
    : false
  const completionParked = paused
    ? resumeAction
      ? resumeAction.reason_code === 'nothing_to_continue' || pauseKind === 'completion_standby'
      : legacy.completionParked
    : false
  // A closeout in flight is not "parked": resume resumes the closeout's outcome.
  const resumeBlocked = paused && resumeAction ? !resumeAction.enabled : false
  // provider_fault 暂停（模型连不上）机器码还在，徽标只有这一句；具体故障类
  // 别服务端不再细分。
  const modelFaultLabel = paused && pauseKind === 'provider_fault' ? '模型异常' : undefined
  // 运行窗口关闭（4zcontrol）同理只认机器码；下次启动的时刻走下一步状态句，
  // 徽标不带时间戳。
  const runWindowLabel = paused ? runWindowBadgeText(pauseKind) : undefined

  // The board counters are a quiet meta line, not chips: label at 11px ink-3,
  // the number mono/tabular at ink-2, groups separated by a hairline. They sit
  // on the header's lower row next to the snapshot/live/token meta, so the top
  // row stays "what can I do" and never competes with the title.
  //
  // 图谱页例外：那一页自带「快照已载 / 实时 / tokens」同一条状态线，计数由
  // GraphPanel 用同一个 BoardCounters 画在同一个容器里——分开注入会在 在跑 与
  // 快照已载 之间留下一条对不齐的缝。
  const stats = view === 'overview' || view === 'graph' ? null : (
    <BoardCounters board={board} running={running} />
  )

  // The project-wide controls ride in every page banner (ProjectChromeContext),
  // so the kill switch is never buried in one view. One compact size (h-8) and
  // one hierarchy: a single primary CTA (新建意图) on the right, the rest
  // outline/ghost so the header has one thing to click first.
  //
  // Frequent state controls (pause/resume, account route) stay direct. 更多 is
  // the one stable entry for the rest: jumps that leave this page (运行态势,
  // 项目设置) plus the paused-only closeout/append actions. Keeping the trigger
  // constant matters more than the item count — a trigger that appears and
  // disappears with state moves every neighbour after it.
  //
  // 跑一轮 is gone on purpose: the decider loop already wakes on ledger changes,
  // heartbeat, retry, its own deadline and restart/resume. The button only
  // queued `Wake("operator")`, i.e. a forced round on an unchanged board — no
  // new input, one more model turn, and its visibility never checked whether a
  // round was already in flight.
  const appendGoalReady = paused && (projectClosed || finished) && (board?.goals.total ?? 0) > 0
  const moreActions: {
    key: string
    label: string
    title: string
    icon: ReactNode
    onClick: () => void
    disabled?: boolean
  }[] = []
  if (closeoutGoal) {
    moreActions.push({
      key: 'closeout',
      label: '收口项目并完成目标',
      title: '让commander核对已有事实与证据并整理收口；项目保持暂停',
      icon: <Target className="h-4 w-4" />,
      onClick: () => setSealGoal(closeoutGoal),
    })
  }
  if (appendGoalReady) {
    moreActions.push({
      key: 'append-goal',
      label: '追加目标并继续',
      title: '追加一个新的独立目标，并按这次显式操作恢复派发；旧目标的完成收据保持不变。普通消息不会自动恢复暂停的项目。',
      icon: <Target className="h-4 w-4" />,
      onClick: () => setAppendGoalOpen(true),
    })
  }
  if (!situationActive) {
    moreActions.push({
      key: 'situation',
      label: '运行态势',
      title: '运行态势：全屏现场',
      icon: <Radar className="h-4 w-4" />,
      onClick: () => selectView('situation'),
    })
  }
  if (view !== 'settings') {
    moreActions.push({
      key: 'project-settings',
      label: '项目设置',
      title: '项目设置：范围、围栏与派发默认值',
      icon: <FolderCog className="h-4 w-4" />,
      onClick: () => selectView('settings'),
    })
  }

  const controls = (
    <>
      {modelFaultLabel && (
        <Badge size="sm" variant="warning" title={pauseReason} className="shrink-0">
          {modelFaultLabel}
        </Badge>
      )}
      {runWindowLabel && (
        <Badge size="sm" variant="warning" title={pauseReason} className="shrink-0">
          {runWindowLabel}
        </Badge>
      )}
      {commanderStoodBy && (
        <Badge size="sm" variant="warning" title={pauseReason} className="min-w-0">
          {/* The header's last yield before the untouchables: when the one-line
              row is squeezed this badge truncates instead of wrapping, and the
              full reason stays in the title. The inner span carries the
              ellipsis — text-overflow does not apply to the flex container
              itself. */}
          <span className="min-w-0 truncate">commander请求停止 · 目标仍未达成</span>
        </Badge>
      )}
      {projectClosed && (
        <Badge size="sm" variant="success" title={pauseReason} className="shrink-0">
          已收口
        </Badge>
      )}
      {finished && (
        <Badge size="sm" variant="success" title={pauseReason} className="shrink-0">
          已完成
        </Badge>
      )}
      {board && (
        <Button
          size="sm"
          variant={completionParked ? 'ghost' : 'outline'}
          className="gap-1.5 px-3"
          aria-label={paused ? (commanderStoodBy ? '继续当前目标' : '继续项目') : '暂停项目'}
          onClick={() => toggleProject(commanderStoodBy ? currentGoal?.id : undefined)}
          disabled={pausing || resumeBlocked || (!paused && pauseAction?.enabled === false)}
          title={
            commanderStoodBy
              ? `恢复项目并唤醒commander，继续当前目标「${currentGoal?.statement ?? ''}」，不新增目标`
              : paused
                ? (resumeAction?.reason ?? (pauseReason ? `${pauseReason}；点「继续项目」恢复决策` : '继续项目：commander恢复决策，并重新派发待办意图'))
                : (pauseAction?.reason ?? '暂停项目：停止commander，并取消所有正在跑的 run')
          }
        >
          {paused ? <Play className="h-4 w-4" /> : <Pause className="h-4 w-4" />}
          <span className="whitespace-nowrap">
            {paused ? (commanderStoodBy ? '继续当前目标' : '继续项目') : '暂停项目'}
          </span>
        </Button>
      )}
      {/* The LLM account chain rides here too: the operator switches accounts
          without leaving the engagement. It renders nothing until the route
          has ≥2 usable keys, so single-key pages stay as they were. */}
      <LlmRouteSwitcher />
      {moreActions.length > 0 && (
        <Popover>
          <PopoverTrigger asChild>
            <Button size="sm" variant="ghost" className="gap-1.5 px-3" aria-label="更多项目操作" title="更多项目操作">
              <span className="whitespace-nowrap">更多</span>
            </Button>
          </PopoverTrigger>
          <PopoverContent align="end" className="w-60 p-1.5">
            {moreActions.map((action) => (
              <Button
                key={action.key}
                size="sm"
                variant="ghost"
                className="w-full justify-start"
                onClick={action.onClick}
                disabled={action.disabled}
                title={action.title}
              >
                {action.icon} {action.label}
              </Button>
            ))}
          </PopoverContent>
        </Popover>
      )}
      {/* One saturated action per page: the graph page itself has no other
          primary, so 新建意图 owns the accent there. Other pages have their own
          page-level CTA (新建目标 / 下发 …), so the shared chrome stays out of
          their header. */}
      {view === 'graph' && (
        <Button
          size="sm"
          className="gap-1.5 px-3"
          aria-label="新建意图"
          title="新建意图"
          onClick={() => setCreating(true)}
        >
          <Plus className="h-4 w-4" />
          <span className="whitespace-nowrap">新建意图</span>
        </Button>
      )}
    </>
  )

  // The map and the immersive board own their bottom edge (legend, minimap,
  // live strip). Everywhere else the dock gets a reserved strip below the page.
  const showDock = view !== 'graph' && !situationActive

  return (
    <div className="flex h-full w-full flex-col gap-3 overflow-hidden p-3 lg:flex-row">
      {/* ---- left rail ---- */}
      {situationActive && situationImmersive ? null : (
      <ConsoleRail
        title="项目工作区"
        active={view}
        context={
          <Select value={current} onValueChange={switchProject}>
            <SelectTrigger
              className="h-9 w-full border-hairline bg-surface-2/60 text-caption text-ink-2"
              aria-label="切换项目"
              title={projects.find((p) => p.id === current)?.scope || '范围未指定'}
            >
              <SelectValue placeholder="项目" />
            </SelectTrigger>
            <SelectContent>
              {projects.map((p) => (
                <SelectItem key={p.id} value={p.id} className="text-caption">
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
        footer={
          <div className="space-y-1.5">
            <FreshnessPill state={boardState} intervalMs={5000} label="项目数据" />
            <Button
              size="sm"
              variant="ghost"
              className="w-full justify-start gap-2 text-ink-2"
              onClick={() => window.location.assign('/g/')}
              title="项目、全局漏洞库、POC 库与模型设置"
            >
              <Globe className="h-4 w-4 text-ink-3" />
              全局控制台
            </Button>
          </div>
        }
      >
        <nav aria-label="项目导航" className="min-h-0 flex-1 space-y-2 overflow-y-auto px-3 pb-4">
          {NAV_GROUPS.map((group, index) => (
            <div key={group[0]}>
              {index > 0 && <div className="mx-1 mb-2 mt-3 border-t border-hairline" />}
              <div className="space-y-0.5">
                {group.map((id) => {
                  const item = NAV.find((entry) => entry.id === id)!
                  return (
                    <SideNav
                      key={item.id}
                      active={view === item.id}
                      icon={item.icon}
                      label={item.label}
                      // The inbox lives on the 决策 page (its first tab after
                      // 决策), so the badge follows the block instead of
                      // advertising work on a page that no longer shows it.
                      badge={item.id === 'commander' ? badge?.text : undefined}
                      badgeTitle={item.id === 'commander' ? badge?.title : undefined}
                      onClick={() => selectView(item.id)}
                      onIntent={() => prefetchRegistry.prefetch(item.id)}
                    />
                  )
                })}
              </div>
            </div>
          ))}
        </nav>
      </ConsoleRail>
      )}

      {/* ---- main ---- */}
      <div className={`flex min-h-0 min-w-0 flex-1 flex-col${showDock ? ' pb-14' : ''}`}>
        <ProjectChromeContext.Provider
          value={{
            stats,
            controls,
            projectName,
            error: actionError || loadError || (graphActive ? graph.error || runsError : undefined),
          }}
        >
          {view === 'graph' ? (
            <Suspense fallback={<PageSkeleton />}>
              <GraphPanel
                current={current}
                project={project}
                board={board}
                graph={graph}
                selected={selected}
                onSelect={select}
                onNavigate={selectView}
                onOpenRun={openRun}
                onOpenIntent={openIntent}
                onOpenParticipantConversation={openParticipantConversation}
                onCreateIntent={() => setCreating(true)}
                onRefresh={refresh}
                onError={setRunsError}
              />
            </Suspense>
          ) : (
            <div className="min-h-0 flex-1 overflow-hidden">
              <Suspense fallback={<PageSkeleton />}>{panel}</Suspense>
            </div>
          )}
        </ProjectChromeContext.Provider>
      </div>

      {showDock && (
        <ProjectDock view={view} onSelect={selectView} onCreateIntent={() => setCreating(true)} />
      )}

      <CreateIntentDialog open={creating} onOpenChange={setCreating} onCreated={(id) => { refresh(); openIntent(id) }} />
      <AppendGoalDialog
        projectID={current}
        open={appendGoalOpen}
        onOpenChange={setAppendGoalOpen}
        paused={paused}
        pauseReason={pauseReason}
        onPartial={() => { setGoalRefreshSeq((n) => n + 1); refresh() }}
        onCompleted={() => {
          // The goal exists now; the board (pause state) and the overview's own
          // goals poll must both re-read, so "追加目标并继续" shows the result.
          setGoalRefreshSeq((n) => n + 1)
          refresh()
        }}
      />
      <SealGoalDialog
        goal={sealGoal}
        open={!!sealGoal}
        paused={paused}
        onOpenChange={(open) => { if (!open) setSealGoal(null) }}
        onSealed={() => {
          // The board now says the goal is met; the banner switches to 已收口.
          // The project deliberately stays paused: sealing is not resuming.
          setSealGoal(null)
          setGoalRefreshSeq((n) => n + 1)
          refresh()
        }}
      />
    </div>
  )
}
