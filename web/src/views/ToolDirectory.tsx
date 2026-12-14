import { useCallback, useMemo, useState, type ReactNode } from 'react'
import { Command, FolderSearch, Package, RefreshCw, Terminal, Wrench } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  EmptyState,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  StatTile,
  StatusIndicator,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { SearchField } from '@/components/SearchField'
import { api, projectID } from '@/lib/api'
import { NO_HOST_CATALOG, useAppsProject } from '@/lib/apps-project'
import { fmtBytes, fmtInt, fmtTime } from '@/lib/format'
import { useLoad, usePoll, type AsyncState } from '@/lib/hooks'
import { commandKind, filterCatalog, filterCommands, type CommandKind } from '@/lib/tools'
import type { RuntimeToolsResponse, ToolsResponse } from '@/lib/types'

const TOOL_SOURCE_LABEL: Record<string, string> = {
  journal: '有调用记录',
  command: '宿主声明',
  arsenal: '已装文件',
}

const toolSourceLabel = (source: string) => TOOL_SOURCE_LABEL[source] ?? source

const categories = [
  { id: 'tools', label: '全部工具', icon: Wrench },
  { id: 'native', label: '原生命令', icon: Terminal },
  { id: 'runtime', label: '会话控制', icon: Command },
] as const

/**
 * 工具目录按项目读取（`/p/<项目>/api/tools`）：宿主声明的命令、本机 arsenal
 * 文件与这个项目里有证据的工具。项目壳里项目是定的；应用目录在实例面，由
 * 操作员选一个项目。调用记录属于项目，留在执行环境的「工具调用」页；本页不
 * 重复渲染。
 */
export function ToolDirectoryView({
  data,
  runtime,
  picker,
}: {
  data: AsyncState<ToolsResponse>
  runtime: AsyncState<RuntimeToolsResponse>
  /** 实例面上选项目的控件；项目壳里不传。 */
  picker?: ReactNode
}) {
  const [kind, setKind] = useState<CommandKind>('tools')
  const [query, setQuery] = useState('')
  const commands = runtime.data?.commands ?? []
  const catalog = data.data?.catalog ?? []
  const arsenal = data.data?.arsenal ?? []
  const filteredCatalog = useMemo(() => filterCatalog(catalog, query), [catalog, query])
  const filtered = filterCommands(commands, kind, query)
  const roots = data.data?.tool_roots ?? []
  const connected = runtime.data?.state === 'connected'
  const refreshing = runtime.refreshing || data.refreshing
  const refresh = () => { data.reload(); runtime.reload() }

  const metrics = [
    { label: '宿主命令', value: connected ? fmtInt(commands.length) : '—', hint: connected ? '来自运行中的默认宿主' : '等待宿主目录', icon: Wrench },
    { label: '有证据的工具', value: data.data ? fmtInt(catalog.length) : '—', hint: '调用记录 · 宿主声明 · 已装文件', icon: Terminal },
    { label: '本机工具文件', value: data.data ? fmtInt(arsenal.length) : '—', hint: '实例与用户 arsenal 目录', icon: Package },
  ]

  return (
    <Page
      title="应用目录"
      meta="工具 · 按项目读取"
      actions={
        <Button size="sm" variant="outline" disabled={refreshing} aria-label="刷新工具目录" onClick={refresh}>
          <RefreshCw className={refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} />
          {refreshing ? '刷新中…' : '刷新'}
        </Button>
      }
    >
      <div className="space-y-4">
        {picker}
        {data.error && (
          <Callout tone="destructive">
            {data.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={refresh}>
              重试
            </Button>
          </Callout>
        )}
        {runtime.error && (
          <Callout tone="destructive">
            读取宿主目录失败：{runtime.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={refresh}>
              重试
            </Button>
          </Callout>
        )}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
          {metrics.map(({ label, value, hint, icon: Icon }) => (
            <div key={label} className="zrcin-panel rounded-xl p-4">
              <StatTile
                label={label}
                value={value}
                hint={hint}
                size="lg"
                icon={<Icon className="h-3.5 w-3.5" />}
              />
            </div>
          ))}
        </div>

        <Panel
          title="宿主能力目录"
          extra={
            <StatusIndicator
              compact
              status={connected ? 'success' : 'idle'}
              label={runtime.loading ? '读取中' : connected ? '已连接' : '未连接'}
            />
          }
        >
          <div className="mb-3 flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div className="min-w-0 flex-1 text-caption leading-relaxed text-ink-2">
              <p>「全部工具」汇总有证据的工具：运行日志里的调用、宿主声明的命令与已安装的工具文件；AI 工具（如 github_search）没有命令前缀，也在这里。其它类别只列当前默认宿主声明的命令。是否可用仍以实际执行结果为准。</p>
              {connected && (
                <p className="zrcin-break mt-1 font-mono text-meta leading-4 text-ink-3">
                  {runtime.data?.agent_id} · {runtime.data?.provider || '未报告模型提供方'} / {runtime.data?.model || '未报告模型'} · {fmtTime(runtime.data?.checked_at)}
                </p>
              )}
            </div>
            <SearchField
              className="sm:w-64"
              search
              value={query}
              onChange={setQuery}
              placeholder="搜索名称、说明或用法"
              ariaLabel="搜索工具与命令"
            />
          </div>

          {runtime.data?.error && <div className="mb-3"><Callout tone="warning">{runtime.data.error}</Callout></div>}
          {runtime.data?.model_error && <div className="mb-3"><Callout tone="warning">模型配置异常：{runtime.data.model_error}</Callout></div>}

          <div className="mb-3 flex flex-wrap gap-1.5" role="group" aria-label="能力类别">
            {categories.map(({ id, label, icon: Icon }) => (
              <Chip key={id} active={kind === id} onClick={() => setKind(id)}>
                <Icon className="h-3.5 w-3.5" />
                {label}
                <span className="zrcin-nums font-mono text-meta opacity-70">
                  {id === 'tools' ? catalog.length : commands.filter(command => commandKind(command) === id).length}
                </span>
              </Chip>
            ))}
          </div>

          {(kind === 'tools' ? data.loading && !data.data : runtime.loading) ? (
            <SkeletonList count={3} />
          ) : kind === 'tools' ? (
            filteredCatalog.length > 0 ? (
              <div className="grid gap-2 md:grid-cols-2 2xl:grid-cols-3">
                {filteredCatalog.map((tool) => (
                  <article key={tool.name} className="zrcin-inset min-w-0 rounded-lg p-3 transition-colors hover:border-ink-3/30">
                    <h3 className="zrcin-break font-mono text-ui font-semibold leading-5 text-ink">{tool.name}</h3>
                    <div className="mt-1 flex flex-wrap gap-1.5">
                      <Badge size="sm" variant="muted">{toolSourceLabel(tool.source)}</Badge>
                      {tool.calls > 0 && <Badge size="sm" variant="secondary">{fmtInt(tool.calls)} 次调用</Badge>}
                    </div>
                    {tool.description && (
                      <p className="zrcin-break mt-1.5 whitespace-pre-wrap text-caption leading-relaxed text-ink-2">{tool.description}</p>
                    )}
                    {tool.usage && (
                      <p className="zrcin-break mt-2 rounded-md bg-surface-2/70 px-2.5 py-2 font-mono text-meta leading-relaxed text-ink-3">{tool.usage}</p>
                    )}
                  </article>
                ))}
              </div>
            ) : (
              <EmptyState
                icon={Wrench}
                title={query ? '没有匹配的工具' : '还没有工具证据'}
                description={query ? undefined : '工具被调用、被宿主声明或作为文件安装后会出现在这里。'}
                action={query ? <Button size="sm" variant="outline" onClick={() => setQuery('')}>清除搜索</Button> : undefined}
              />
            )
          ) : filtered.length > 0 ? (
            <div className="grid gap-2 md:grid-cols-2 2xl:grid-cols-3">
              {filtered.map(command => (
                <article key={command.name} className="zrcin-inset min-w-0 rounded-lg p-3 transition-colors hover:border-ink-3/30">
                  <h3 className="zrcin-break font-mono text-ui font-semibold leading-5 text-ink">{command.name}</h3>
                  {command.description && (
                    <p className="zrcin-break mt-1.5 whitespace-pre-wrap text-caption leading-relaxed text-ink-2">{command.description}</p>
                  )}
                  {command.usage && (
                    <p className="zrcin-break mt-2 rounded-md bg-surface-2/70 px-2.5 py-2 font-mono text-meta leading-relaxed text-ink-3">{command.usage}</p>
                  )}
                </article>
              ))}
            </div>
          ) : (
            <EmptyState
              icon={Wrench}
              title={query ? '没有匹配的能力' : connected ? '宿主未报告此类能力' : '暂时没有宿主目录'}
              description={query ? undefined : connected ? undefined : '宿主连接恢复后刷新。'}
              action={query ? <Button size="sm" variant="outline" onClick={() => setQuery('')}>清除搜索</Button> : undefined}
            />
          )}
        </Panel>

        <Panel title="本机工具文件" extra={<Badge size="sm" variant="muted">{arsenal.length}</Badge>}>
          <p className="mb-3 text-caption leading-relaxed text-ink-2">
            工具由 harness 的 arsenal 管理，跨项目共享，删除项目时保留。文件与版本来自安装目录及清单；文件存在不代表可执行或已进入当前宿主环境。
          </p>
          {data.loading ? (
            <SkeletonList count={3} />
          ) : arsenal.length === 0 ? (
            <EmptyState icon={Package} title="没有检测到工具文件" description="安装到实例或用户 arsenal 目录后刷新查看。" />
          ) : (
            <div className="divide-y divide-hairline">
              {arsenal.map(tool => (
                <div key={tool.name} className="py-2.5 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="zrcin-break font-mono text-caption font-medium text-ink">{tool.name}</span>
                    {tool.version && <Badge size="sm" variant="secondary">{tool.version}</Badge>}
                    {tool.source && <Badge size="sm" variant="muted">{tool.source}</Badge>}
                    <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{fmtBytes(tool.size)}</span>
                  </div>
                  {tool.dirs?.map(dir => (
                    <p key={dir} className="zrcin-break mt-1 font-mono text-meta leading-4 text-ink-3">{dir}</p>
                  ))}
                </div>
              ))}
            </div>
          )}

          {/* Where the instance looked, and whether PATH carries it. Without
              this, "no tool files" is indistinguishable from "wrong directory
              or PATH not set" — the two failures have different fixes. */}
          {roots.length > 0 && (
            <div className="mt-3 border-t border-hairline pt-2.5">
              <h3 className="mb-1.5 flex items-center gap-1.5 text-meta font-medium text-ink-3">
                <FolderSearch className="h-3.5 w-3.5" />
                工具根目录
              </h3>
              <div className="space-y-2">
                {roots.map(root => (
                  <div key={`${root.source}:${root.path}`} className="min-w-0 text-meta leading-4">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="zrcin-break font-mono text-ink-2">{root.bin}</span>
                      <Badge size="sm" variant="muted">{root.source}</Badge>
                      <Badge size="sm" variant="secondary">{root.exists ? '已装工具' : '未装工具'}</Badge>
                      {root.path_injected && <Badge size="sm" variant="muted">在 PATH</Badge>}
                    </div>
                    {root.note && <p className="zrcin-break mt-0.5 text-ink-3">{root.note}</p>}
                  </div>
                ))}
              </div>
              {data.data?.tool_roots_note && (
                <p className="zrcin-break mt-1.5 text-meta leading-4 text-ink-3">{data.data.tool_roots_note}</p>
              )}
            </div>
          )}
        </Panel>
      </div>
    </Page>
  )
}

export function ToolDirectory() {
  // In a project shell the project is fixed. On the instance 应用目录 the
  // catalog still belongs to one project, so the operator picks it there
  // (shared with the 技能 tab); nothing is requested before that.
  const [active, setPicked] = useAppsProject()
  const projects = useLoad(api.projects, [])
  const data = usePoll(
    useCallback(() => (active ? api.tools(active) : Promise.resolve(NO_PROJECT_TOOLS)), [active]),
    active ? 10000 : 0,
    [active],
  )
  const runtime = useLoad(
    useCallback(() => (active ? api.runtimeTools(active) : Promise.resolve(NO_HOST_CATALOG)), [active]),
    [active],
  )

  const picker = projectID() ? undefined : (
    <div className="flex items-center gap-2">
      <span className="text-meta text-ink-3">项目</span>
      <Select value={active || undefined} onValueChange={setPicked}>
        <SelectTrigger className="w-64" aria-label="工具目录所属项目">
          <SelectValue placeholder="选一个项目" />
        </SelectTrigger>
        <SelectContent>
          {(projects.data ?? []).map((project) => (
            <SelectItem key={project.id} value={project.id}>{project.name}</SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
  if (!active) {
    return (
      <Page title="应用目录" meta="工具 · 按项目读取">
        {picker}
        <EmptyState
          icon={Wrench}
          title="选一个项目"
          description="工具目录按项目读取：宿主声明的命令、本机 arsenal 文件，以及这个项目里有调用记录的工具。"
        />
      </Page>
    )
  }
  return <ToolDirectoryView data={data} runtime={runtime} picker={picker} />
}

const NO_PROJECT_TOOLS: ToolsResponse = {
  leaderboard: [], catalog: [], recent_calls: [], runs_scanned: 0, arsenal: [],
}
