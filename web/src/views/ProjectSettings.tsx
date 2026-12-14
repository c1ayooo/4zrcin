// 项目设置页（项目壳 rail 项，?view=settings）：一个项目的"起飞前检查"。
// 只汇总 shell 所在的这个项目：它是什么（起点/目标/约束）、会拒绝什么（围栏）、
// 网从哪里出去（出口代理）、什么时候能跑（运行窗口）、遇到 WAF 怎么认（WAF
// 识别）、跑多快（派发默认值）。
// 不列实例上的全部项目，也不读 ?project=；跨项目切换由外壳的项目选择器负责。
//
// 一份资源只留一个编辑入口：围栏与出口在本页编辑（机器可读约束属于设置），
// 三份文本留在项目文档页（整篇编辑 + 修订历史），本页只给摘要与深链。

import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { Badge, Button, Callout, EmptyState, Skeleton, StatTile } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { ProjectSettingsCard } from '@/components/ProjectSettingsCard'
import { RunWindowPanel } from '@/components/RunWindowPanel'
import { WafPolicyPanel } from '@/components/WafPolicyPanel'
import { EgressProxyPanel, ScopeRulesPanel } from '@/components/ScopeRulesCard'
import { api } from '@/lib/api'
import { documentRevisionNote } from '@/lib/documents'
import { useLoad } from '@/lib/hooks'
import type { AsyncState } from '@/lib/hooks'
import { durationLabel } from '@/lib/settings'
import type { DocumentsResponse, Goal, ProjectInfo, ScopeRulesView } from '@/lib/types'

type Tone = 'success' | 'warning' | 'info' | 'muted'

export function ProjectSettings({ current }: { current: string }) {
  const index = useLoad(api.projectIndex, [])
  const documents = useLoad(api.documents, [])
  const goals = useLoad(api.goals, [])
  const scope = useLoad(api.scopeRules, [])
  const egress = useLoad(api.egressProxy, [])
  const runWindow = useLoad(api.runWindow, [])
  const wafPolicy = useLoad(api.wafPolicy, [])
  const [dirty, setDirty] = useState(false)
  const onDirty = useCallback((_id: string, value: boolean) => setDirty(value), [])
  const onRunWindowDirty = useCallback((value: boolean) => setDirty(value), [])
  const onWafPolicyDirty = useCallback((value: boolean) => setDirty(value), [])

  // 半填的草稿跟着当前项目走：关窗前给出浏览器原生的未保存提醒。
  useEffect(() => {
    if (!dirty) return
    const prevent = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', prevent)
    return () => window.removeEventListener('beforeunload', prevent)
  }, [dirty])

  const project = index.data?.projects.find((item) => item.id === current)
  const defaults = {
    max_runs: index.data?.max_runs ?? 0,
    round_timeout_seconds: index.data?.round_timeout_seconds ?? 0,
  }
  const goal = goalForDocuments(documents.data, goals.data)

  return <Page title="项目设置">
    <div className="@container mx-auto w-full max-w-[88rem] space-y-4">
      {index.error && (
        <Callout tone="destructive">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <span className="min-w-0 zrcin-break">项目设置读取失败：{index.error}</span>
            <Button size="sm" variant="ghost" onClick={index.reload} disabled={index.loading || index.refreshing}>
              {index.refreshing ? '重试中…' : '重试'}
            </Button>
          </div>
        </Callout>
      )}
      {index.loading && !index.data && (
        <div className="space-y-4">
          <Skeleton className="h-40 w-full rounded-xl" />
          <Skeleton className="h-56 w-full rounded-xl" />
        </div>
      )}
      {index.data && !project && (
        <Panel title="当前项目">
          <EmptyState
            title="当前项目不可用"
            description="项目列表里没有这个当前项目，重新读取后再试。"
            action={<Button variant="outline" onClick={index.reload} disabled={index.refreshing}>重新读取</Button>}
          />
        </Panel>
      )}
      {project && index.data && (
        <>
          <ProjectOverview project={project} defaults={defaults} fence={scope.data} goal={goal} />
          <div className="grid gap-4 @3xl:grid-cols-[minmax(0,1.15fr)_minmax(0,0.85fr)]">
            <div className="flex min-w-0 flex-col gap-4">
              <TaskDefinitionCard project={project} documents={documents} goal={goal} />
              <ScopeRulesPanel scope={scope} />
            </div>
            <div className="flex min-w-0 flex-col gap-4">
              <ProjectSettingsCard
                key={project.id}
                project={project}
                defaults={defaults}
                onSaved={index.reload}
                onDirty={onDirty}
              />
              <EgressProxyPanel egress={egress} />
              <RunWindowPanel settings={runWindow} onSaved={index.reload} onDirtyChange={onRunWindowDirty} />
              <WafPolicyPanel settings={wafPolicy} onDirtyChange={onWafPolicyDirty} />
            </div>
          </div>
        </>
      )}
    </div>
  </Page>
}

function ProjectOverview({ project, defaults, fence, goal }: {
  project: ProjectInfo
  defaults: { max_runs: number; round_timeout_seconds: number }
  fence?: ScopeRulesView
  goal?: Goal
}) {
  const roundTimeout = project.round_timeout === '0'
    ? '不限'
    : project.round_timeout || durationLabel(defaults.round_timeout_seconds)
  const fenceState = fenceStatus(fence)
  const goalState = goalStatus(goal)
  return <Panel
    title="项目概览"
    extra={<Badge variant={project.running > 0 ? 'primary' : 'muted'} size="sm">
      {project.running > 0 ? `执行中 ${project.running}` : '未在执行'}
    </Badge>}
    bodyClassName="@container space-y-4"
  >
    <div className="space-y-1">
      <h2 className="break-words text-h4 text-ink-1">{project.name}</h2>
      <div className="break-all font-mono text-caption text-ink-3">{project.id}</div>
    </div>
    {/* 这一页先回答"能不能继续跑"：围栏有没有真的在拦、目标还在不在。
        状态句在名字下面，先于任何计数。 */}
    {(fenceState || goalState) && (
      <div className="flex flex-wrap items-center gap-1.5">
        {fenceState && <Badge size="sm" variant={fenceState.tone}>围栏 {fenceState.label}</Badge>}
        {goalState && <Badge size="sm" variant={goalState.tone}>目标 {goalState.label}</Badge>}
      </div>
    )}
    {project.scope && <p className="zrcin-break text-caption text-ink-2"><span className="text-ink-3">范围：</span>{project.scope}</p>}
    {project.description && <p className="zrcin-break text-body text-ink-2">{project.description}</p>}
    {/* 账本计数在页头条里始终可见（意图/事实/证据/在跑），这里只留派发参数，
        不把同一组数字再排一遍。 */}
    <div className="grid grid-cols-1 gap-x-4 gap-y-4 border-t border-hairline pt-4 @sm:grid-cols-3">
      <StatTile
        label="生效并发"
        value={project.max_runs_effective || '不限'}
        hint={project.max_runs == null ? '跟随实例' : '项目覆盖'}
      />
      <StatTile
        label="单轮时限"
        value={roundTimeout}
        hint={project.round_timeout ? '项目覆盖' : '跟随实例'}
      />
      <StatTile label="创建日期" value={project.created.slice(0, 10) || '未知'} />
    </div>
  </Panel>
}

/**
 * 起点 / 目标 / 约束：只给摘要与修订号，正文编辑留在项目文档页。目标一行额外带
 * 状态（进行中 / 已达成 / 收据失效 / 已关闭），因为"这单还算不算完"要在这里
 * 就能看到，不必去状态页翻回执。
 */
function TaskDefinitionCard({ project, documents, goal }: {
  project: ProjectInfo
  documents: AsyncState<DocumentsResponse>
  goal?: Goal
}) {
  const docs = documents.data?.documents
  const goalBadge = goalStatus(goal)
  return <Panel
    title="任务定义"
    extra={
      <a
        href={`/p/${encodeURIComponent(project.id)}/?view=docs`}
        className="text-caption text-info underline decoration-hairline underline-offset-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        打开项目文档
      </a>
    }
    bodyClassName="@container"
  >
    {documents.loading && !documents.data ? (
      <Skeleton className="h-32 w-full rounded-lg" />
    ) : documents.error ? (
      <Callout tone="destructive">文档没读到：{documents.error}</Callout>
    ) : (
      <dl className="divide-y divide-hairline">
        <DefinitionRow
          term="起点"
          text={docs?.scope?.text}
          note={docs?.scope ? documentRevisionNote('scope', docs.scope) : undefined}
        />
        <DefinitionRow
          term="目标"
          text={docs?.goal?.text}
          note={docs?.goal ? documentRevisionNote('goal', docs.goal) : undefined}
          badge={goalBadge && <Badge size="sm" variant={goalBadge.tone}>{goalBadge.label}</Badge>}
        />
        <DefinitionRow
          term="约束"
          text={docs?.constraints?.text}
          note={docs?.constraints ? documentRevisionNote('constraints', docs.constraints) : undefined}
        />
      </dl>
    )}
  </Panel>
}

function DefinitionRow({ term, text, note, badge }: {
  term: string
  text?: string
  note?: string
  badge?: ReactNode
}) {
  return <div className="grid gap-1 py-3 first:pt-0 last:pb-0 @xl:grid-cols-[4.5rem_minmax(0,1fr)] @xl:gap-3">
    <dt className="text-caption font-medium text-ink-3 @xl:pt-0.5">{term}</dt>
    <dd className="min-w-0 space-y-1.5">
      <p className="line-clamp-2 whitespace-pre-line zrcin-break text-ui text-ink-1">{text?.trim() || '（空）'}</p>
      {(note || badge) && (
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-meta text-ink-3">
          {badge}
          {note && <span>{note}</span>}
        </div>
      )}
    </dd>
  </div>
}

/** 状态必须属于页面上这段目标文字：文档自带 goal_id，按它认；只有文档还没带
 *  id 时才退回"当前目标"，不能让 A 目标的收据状态挂在 B 的陈述旁边。 */
function goalForDocuments(documents?: DocumentsResponse, goals?: Goal[]): Goal | undefined {
  const id = documents?.documents.goal?.goal_id
  return (id ? goals?.find((item) => item.id === id) : undefined) ?? currentGoal(goals)
}

/** 当前目标 = 最早一条未达成、未关闭的目标；没有就退回最近一条已收口的目标，
 *  让状态行仍能说出这单的结果。 */
function currentGoal(goals?: Goal[]): Goal | undefined {
  if (!goals?.length) return undefined
  return goals.find((item) => !item.closed && !item.met)
    ?? goals.find((item) => item.met && item.receipt_stale)
    ?? goals.find((item) => item.met)
    ?? goals[0]
}

function goalStatus(goal?: Goal): { label: string; tone: Tone } | undefined {
  if (!goal) return undefined
  if (!goal.met && !goal.closed) return { label: '进行中', tone: 'info' }
  if (goal.met && goal.receipt_stale) return { label: '收据失效', tone: 'warning' }
  if (goal.met) return { label: '已达成', tone: 'success' }
  return { label: '已关闭', tone: 'muted' }
}

/** 围栏三种"拦不住"的状态各有各的下一步：没配置要配，停用了要开，影子只打标。
 *  未加载完时不猜，宁可不出徽标。 */
function fenceStatus(view?: ScopeRulesView): { label: string; tone: Tone } | undefined {
  if (!view) return undefined
  const set = view.set
  if (!view.configured || !set) return { label: '未配置', tone: 'warning' }
  if (!set.enabled) return { label: '已停用', tone: 'warning' }
  if (set.shadow) return { label: '影子（只打标）', tone: 'info' }
  return { label: '已开启', tone: 'success' }
}
