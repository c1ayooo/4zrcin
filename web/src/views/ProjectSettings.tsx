// 项目设置页（项目壳 rail 项，?view=settings）：只汇总当前项目的状态与派发
// 默认值。不再列实例上的全部项目，也不读 ?project=；跨项目切换由外壳的项目
// 选择器负责，本页始终落在 shell 所在的这个项目。

import { useCallback, useEffect, useState } from 'react'
import { Badge, Button, Callout, EmptyState, Skeleton, StatTile } from '@cyber/ui'
import { Page, Panel, pageGutter } from '@/components/Page'
import { ProjectSettingsCard } from '@/components/ProjectSettingsCard'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import { durationLabel } from '@/lib/settings'
import type { ProjectInfo } from '@/lib/types'

export function ProjectSettings({ current }: { current: string }) {
  const index = useLoad(api.projectIndex, [])
  const [dirty, setDirty] = useState(false)
  const onDirty = useCallback((_id: string, value: boolean) => setDirty(value), [])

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

  return <Page title="项目设置" meta={project ? `当前项目 ${project.name}` : undefined}>
    <div className={`mx-auto w-full max-w-[64rem] space-y-4 ${pageGutter}`}>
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
          <ProjectOverview project={project} defaults={defaults} />
          <ProjectSettingsCard
            key={project.id}
            project={project}
            defaults={defaults}
            onSaved={index.reload}
            onDirty={onDirty}
          />
        </>
      )}
    </div>
  </Page>
}

function ProjectOverview({ project, defaults }: {
  project: ProjectInfo
  defaults: { max_runs: number; round_timeout_seconds: number }
}) {
  const roundTimeout = project.round_timeout || durationLabel(defaults.round_timeout_seconds)
  return <Panel
    title="当前项目"
    extra={<Badge variant={project.running > 0 ? 'primary' : 'muted'} size="sm">
      {project.running > 0 ? `执行中 ${project.running}` : '未在执行'}
    </Badge>}
    bodyClassName="@container space-y-4"
  >
    <div className="space-y-1">
      <h2 className="break-words text-h4 text-ink-1">{project.name}</h2>
      <div className="break-all font-mono text-caption text-ink-3">{project.id}</div>
    </div>
    {project.scope && <p className="zrcin-break text-caption text-ink-2"><span className="text-ink-3">范围：</span>{project.scope}</p>}
    {project.description && <p className="zrcin-break text-body text-ink-2">{project.description}</p>}
    <div className="grid grid-cols-2 gap-x-4 gap-y-4 border-t border-hairline pt-4 @md:grid-cols-4">
      <StatTile label="意图" value={project.intents} />
      <StatTile label="事实" value={project.facts} />
      <StatTile label="证据" value={project.evidence} />
      <StatTile label="执行中" value={project.running} />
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
