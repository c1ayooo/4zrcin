import { Suspense, lazy, useEffect, type ComponentType } from 'react'
import {
  ArrowUpRight,
  BookOpen,
  FolderKanban,
  Github,
  Radar,
  LayoutGrid,
  Settings as SettingsIcon,
  ShieldAlert,
  TriangleAlert,
  Waypoints,
} from 'lucide-react'
import { Badge, Button, Callout } from '@cyber/ui'
import { ConsoleRail } from '@/components/ConsoleRail'
import { GlobalChromeContext } from '@/components/Page'
import { PageSkeleton } from '@/components/PageSkeleton'
import { SideNav } from '@/components/SideNav'
import { api, gotoProject } from '@/lib/api'
import { useConsoleLocation, useLoad, usePoll } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { pageTitle } from '@/lib/page-title'
import { mostRecentlyActiveProject } from '@/lib/project-activity'
import type { GithubTab } from '@/views/GitHub'
import { createPrefetchRegistry } from '@/lib/prefetch'

// The instance view: the fleet 态势 page, projects, the shared vulnerability
// library, the template library, the application catalog and the model
// settings. None of it belongs to one engagement, so it lives outside /p/<id>/
// and never shows a project selector. The asset library's pages are a
// project's own (docs/assets.md) — the instance-level identity graph has no
// interface — so assets live in the project shell under 证据 → 资产.
const GLOBAL_NAV = [
  { id: 'fleet', label: '态势', icon: Radar },
  { id: 'projects', label: '项目', icon: FolderKanban },
  // 世界知识与规则库共用一格：一个说能复用什么，一个说这次允许做什么。
  { id: 'kb', label: '知识', icon: BookOpen },
  { id: 'vulns', label: '漏洞库', icon: ShieldAlert },
  { id: 'github', label: '情报', icon: Github },
  // 应用目录是实例级能力与接入面：MCP 注册表、技能、工具与消息共用一格。
  // 旧 ?view=notifications 仍是别名。
  { id: 'apps', label: '应用目录', icon: LayoutGrid },
  { id: 'settings', label: '设置', icon: SettingsIcon },
] as const

type NavView = (typeof GLOBAL_NAV)[number]['id']
type GlobalView = NavView | 'notifications'

// GitHub 情报页自己的三个 tab 也走 `?tab=`（与项目壳合并页一致）。这里只留 id
// 名单，不从懒加载的视图里引入运行时值，否则会把整页提前拉进外壳包。
const GITHUB_TAB_IDS = ['intel', 'rules', 'settings'] as const satisfies readonly GithubTab[]
const KNOWLEDGE_TAB_IDS = ['kb', 'rules'] as const
type KnowledgeTab = (typeof KNOWLEDGE_TAB_IDS)[number]
// 设置页的 tab 与 `?tab=` 同名（页头更新小标深链到 `?tab=update`）。名单只放
// id，不从懒加载的设置页引入运行时值，否则会把整页提前拉进外壳包。
const SETTINGS_TAB_IDS = ['model', 'tools', 'recon', 'network', 'ops', 'update', 'account'] as const
type SettingsTab = (typeof SETTINGS_TAB_IDS)[number]
// 应用目录：MCP 注册表、技能、工具与消息各占一 tab；默认「工具」，旧书签
// `/g/?view=apps`（没有 tab）落在工具目录，`?view=notifications` 落在消息 tab。
// 旧 `?tab=apps`（接入清单）已删除，坏参数退回默认而不是空页。
const APP_TAB_IDS = ['mcp', 'skills', 'tools', 'notifications'] as const
type AppsTab = (typeof APP_TAB_IDS)[number]

// One loader per page, used twice: `lazy` renders it and the hover prefetch
// starts it early. Keeping a single definition means the chunk the rail warms
// is always the chunk the view imports.
const PAGE_LOADERS = {
  fleet: () => import('@/views/Fleet').then((m) => ({ default: m.Fleet })),
  projects: () => import('@/views/Projects').then((m) => ({ default: m.Projects })),
  kb: () => import('@/views/KnowledgeHub').then((m) => ({ default: m.KnowledgeHub })),
  vulns: () => import('@/views/Vulns').then((m) => ({ default: m.Vulns })),
  github: () => import('@/views/GitHub').then((m) => ({ default: m.GitHub })),
  apps: () => import('@/views/Applications').then((m) => ({ default: m.Applications })),
  settings: () => import('@/views/Settings').then((m) => ({ default: m.SettingsPage })),
} satisfies Record<NavView, () => Promise<{ default: ComponentType<any> }>>

// Module scope on purpose: the registry must survive re-renders so a second
// hover on the same row does not start a second download.
const prefetchRegistry = createPrefetchRegistry()
for (const id of Object.keys(PAGE_LOADERS) as NavView[]) {
  prefetchRegistry.register(id, PAGE_LOADERS[id])
}

const Fleet = lazy(PAGE_LOADERS.fleet)
const KnowledgeHub = lazy(PAGE_LOADERS.kb)
const Projects = lazy(PAGE_LOADERS.projects)
const SettingsPage = lazy(PAGE_LOADERS.settings)
const Vulns = lazy(PAGE_LOADERS.vulns)
const GithubView = lazy(PAGE_LOADERS.github)
const Applications = lazy(PAGE_LOADERS.apps)

export function GlobalShell() {
  const location = useConsoleLocation()
  const initialParams = new URLSearchParams(location.search)
  // 规则库并进知识页后，旧书签 ?view=rules 仍然落到规则 tab。
  const rawView = initialParams.get('view')
  // 通知中心并入应用目录后，旧 ?view=notifications 是别名，不再单独占导航格。
  const initial = (rawView === 'rules' ? 'kb' : rawView === 'notifications' ? 'apps' : rawView) as GlobalView | null
  // 深链接 /g/?vuln=<id> 也要落到漏洞库：没有 view 时按详情参数推断，
  // 否则分享出去的漏洞详情链接会停在态势页。
  const initialView = GLOBAL_NAV.some((n) => n.id === initial)
    ? (initial as GlobalView)
    : initialParams.get('vuln')
      ? 'vulns'
      : 'fleet'
  const view: GlobalView = initialView
  // 情报是默认落点；显式 ?tab= 只在合法 id 内生效，坏参数退回默认而不是空页。
  const githubTab: GithubTab = GITHUB_TAB_IDS.find((id) => id === initialParams.get('tab')) ?? 'intel'
  const knowledgeTab: KnowledgeTab = rawView === 'rules'
    ? 'rules'
    : KNOWLEDGE_TAB_IDS.find((id) => id === initialParams.get('tab')) ?? 'kb'
  const appsTab: AppsTab = APP_TAB_IDS.find((id) => id === initialParams.get('tab'))
    ?? (rawView === 'notifications' ? 'notifications' : 'tools')
  const settingsTab: SettingsTab = SETTINGS_TAB_IDS.find((id) => id === initialParams.get('tab')) ?? 'model'
  // The index carries both the projects that loaded and the data-root
  // directories that did not: one request, and the page can say which project is
  // missing instead of quietly showing a shorter list.
  const projects = useLoad(api.projectIndex, [])
  const list = projects.data?.projects ?? []
  const skipped = projects.data?.skipped_projects ?? []
  // A quarantined vuln index hides no project, but every vuln search in this
  // instance returns nothing until it is fixed; `null` is the healthy answer, a
  // missing field is an older build and renders nothing rather than guessing.
  const quarantine = projects.data?.vuln_library_quarantine ?? null
  // 侧栏底部的「进入项目」跟着最近有运行活动的项目走：实例快照给出正在跑的
  // run 和最近一次 run 的时间；快照还没到就退回索引第一个，按钮不闪也不消失。
  const fleet = usePoll(api.fleet, 30000)
  const entryProject = mostRecentlyActiveProject(list, fleet.data?.projects ?? [])
  // The page-header update badge reads the same cached check as the settings
  // panel. A failed check stays silent here: the panel owns the raw reason.
  const update = usePoll(api.updateCheck, 5 * 60 * 1000)
  // The build running right now, from /api/version (the same value the update
  // panel lists). A read failure stays silent: the header never reports errors.
  const build = useLoad(api.version, [])
  const versionChip = build.data ? (
    <span
      className="font-mono text-meta text-ink-3"
      data-testid="global-version"
      title={[
        `当前构建 ${build.data.version}`,
        build.data.commit ? `提交 ${build.data.commit.slice(0, 7)}` : '',
        build.data.build_time ? `构建于 ${build.data.build_time}` : '',
        build.data.dirty ? '工作树有未提交改动' : '',
      ].filter(Boolean).join(' · ')}
    >
      {build.data.version}
    </span>
  ) : null
  const updateBadge = update.data?.state === 'update_available' ? (
    <button
      type="button"
      className="inline-flex shrink-0 items-center rounded-md focus-visible:outline-none"
      aria-label={`有新版本 ${update.data.latest?.tag ?? ''}，打开版本与更新`}
      title={`已发布 ${update.data.latest?.tag ?? '新版本'}，点击查看发布说明`}
      onClick={() => navigate('/g/?view=settings&tab=update')}
    >
      <Badge size="sm" variant="warning">有新版本</Badge>
    </button>
  ) : update.data?.verified ? (
    <button
      type="button"
      className="inline-flex shrink-0 items-center rounded-md focus-visible:outline-none"
      aria-label="更新已下载并校验，等待重启"
      title="更新产物已下载并校验，替换与重启由部署流程执行"
      onClick={() => navigate('/g/?view=settings&tab=update')}
    >
      <Badge size="sm" variant="info">待重启</Badge>
    </button>
  ) : null
  // Header slot: the build identity always shows; the update state appends to it.
  const headerChrome = versionChip || updateBadge ? (
    <span className="flex items-center gap-2">
      {versionChip}
      {updateBadge}
    </span>
  ) : null

  // The tab names the instance page. No "全局" prefix: this shell *is* the
  // instance, and the project pages are the ones that need disambiguating.
  useEffect(() => {
    const current = GLOBAL_NAV.find((item) => item.id === view)
    document.title = pageTitle([current?.label])
  }, [view])

  function select(next: GlobalView) {
    navigate(`/g/?view=${next}`)
  }

  // Tab 点击只换 URL：外壳随 location 重渲染，视图与滚动位置一起落到新 tab。
  function selectGithubTab(next: GithubTab) {
    navigate(`/g/?view=github&tab=${next}`)
  }

  function selectKnowledgeTab(next: KnowledgeTab) {
    navigate(`/g/?view=kb&tab=${next}`)
  }

  function selectAppsTab(next: AppsTab) {
    navigate(`/g/?view=apps&tab=${next}`)
  }

  function selectSettingsTab(next: SettingsTab) {
    navigate(`/g/?view=settings&tab=${next}`)
  }

  return (
    <div className="flex h-full w-full flex-col gap-3 overflow-hidden p-3 lg:flex-row">
      {/* An in-place route change does not re-announce the document title, so the
          current page gets one polite announcement after the view swaps. */}
      <span className="sr-only" role="status" aria-live="polite">
        已打开{GLOBAL_NAV.find((item) => item.id === view)?.label}页面
      </span>
      <ConsoleRail title="全局控制台" active={view} footer={entryProject ? (
        <Button variant="outline" className="h-auto w-full justify-start gap-2 px-2.5 py-2 text-left" aria-label={`进入项目 · ${entryProject.name}`} title={entryProject.name} onClick={() => gotoProject(entryProject.id)}>
          <Waypoints aria-hidden="true" className="size-4 shrink-0 text-ink-3" />
          <span className="min-w-0 flex-1 truncate text-caption">{entryProject.name}</span>
          <ArrowUpRight aria-hidden="true" className="size-3.5 shrink-0 text-ink-3" />
        </Button>
      ) : <div className="px-1 py-1 text-caption text-ink-3">还没有项目</div>}>
        <nav aria-label="全局导航" className="min-h-0 flex-1 space-y-1 overflow-y-auto px-3 pb-4">
          {GLOBAL_NAV.map((item) => (
            <SideNav
              key={item.id}
              active={view === item.id}
              icon={item.icon}
              label={item.label}
              onClick={() => select(item.id)}
              // Hovering the row starts the chunk download, so the click swaps
              // content in instead of showing PageSkeleton.
              onIntent={() => prefetchRegistry.prefetch(item.id)}
            />
          ))}
        </nav>
      </ConsoleRail>

      <div className="flex min-h-0 min-w-0 flex-1 flex-col">
        {/* Shell-level failure only: the content of each page owns its own
            loading/empty states, but a broken project index also breaks the
            rail footer and the project pickers inside pages, so it is surfaced
            once here with a retry instead of being repeated per view. */}
        {projects.error && (
          <div className="shrink-0 px-5 pt-4 sm:px-6 lg:px-8" role="alert">
            <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="min-w-0 zrcin-break">项目列表读取失败：{projects.error}</span>
                <Button
                  size="xs"
                  variant="outline"
                  onClick={projects.reload}
                  disabled={projects.loading || projects.refreshing}
                >
                  {projects.refreshing ? '重试中…' : '重试'}
                </Button>
              </div>
            </Callout>
          </div>
        )}
        {/* No second title bar here: every global view renders its own banner
            (title + meta + actions) through <Page>, so the instance shell
            only supplies navigation. The Suspense fallback mirrors the page
            header so the banner never jumps when the lazy chunk lands. */}
        <div className="min-h-0 flex-1 overflow-hidden">
          <GlobalChromeContext.Provider value={headerChrome}>
            <Suspense fallback={<PageSkeleton />}>
              {view === 'fleet' ? (
                <Fleet />
              ) : view === 'projects' ? (
                <Projects projects={list} skipped={skipped} quarantine={quarantine} current="" onChanged={projects.reload} loading={projects.loading} refreshing={projects.refreshing} onDeleted={(id: string) => {
                  // Commit the confirmed deletion before revalidating. The reload
                  // also retires reads started before the mutation succeeded.
                  const index = projects.data
                  if (index) projects.setData({ ...index, projects: index.projects.filter(project => project.id !== id) })
                  projects.reload()
                }} />
              ) : view === 'kb' ? (
                <KnowledgeHub tab={knowledgeTab} onTab={selectKnowledgeTab} />
              ) : view === 'vulns' ? (
                <Vulns projects={list} />
              ) : view === 'github' ? (
                <GithubView tab={githubTab} onTab={selectGithubTab} />
              ) : view === 'apps' ? (
                <Applications tab={appsTab} onTab={selectAppsTab} />
              ) : (
                <SettingsPage tab={settingsTab} onTab={selectSettingsTab} />
              )}
            </Suspense>
          </GlobalChromeContext.Provider>
        </div>
      </div>
    </div>
  )
}
