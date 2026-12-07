// 项目设置页（项目壳 rail 项，?view=settings）：每个项目的派发默认值
// （执行者并发、指挥官单轮时限）从这里编辑，不再是全局设置页的一组卡片。
//
// 分栏结构沿用 ConsoleView 的 WorkspaceSidebar 模式：侧栏列出实例上的全部
// 项目，让操作员不回全局控制台也能在项目间切换编辑；所选项目经 `?project=`
// 深链接（该参数归本视图所有，切走其他视图时由 shell 清理），缺省编辑当前
// 所在项目，失效的参数不落空——退回当前项目。

import { useCallback, useEffect, useState } from 'react'
import { Callout, EmptyState, ListRow, Skeleton } from '@cyber/ui'
import { Page, pageGutter } from '@/components/Page'
import { ProjectSettingsCard } from '@/components/ProjectSettingsCard'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { api } from '@/lib/api'
import { useConsoleLocation, useLoad } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'

export function ProjectSettings({ current }: { current: string }) {
  const index = useLoad(api.projectIndex, [])
  const location = useConsoleLocation()
  const [listOpen, setListOpen] = useState(false)
  const [dirtyProjects, setDirtyProjects] = useState<Set<string>>(new Set())
  const onDirty = useCallback((id: string, dirty: boolean) => {
    setDirtyProjects(current => {
      if (current.has(id) === dirty) return current
      const next = new Set(current)
      if (dirty) next.add(id)
      else next.delete(id)
      return next
    })
  }, [])
  // 半填的草稿跟着卡片走：关窗前给出浏览器原生的未保存提醒。
  const hasProjectDrafts = dirtyProjects.size > 0
  useEffect(() => {
    if (!hasProjectDrafts) return
    const prevent = (event: BeforeUnloadEvent) => {
      event.preventDefault()
      event.returnValue = ''
    }
    window.addEventListener('beforeunload', prevent)
    return () => window.removeEventListener('beforeunload', prevent)
  }, [hasProjectDrafts])

  const list = index.data?.projects ?? []
  const requested = location.searchParams.get('project') ?? ''
  // 显式 ?project= 优先，其次当前项目，最后第一个项目——失效的 id 永不白屏。
  const selected =
    list.find((p) => p.id === requested) ?? list.find((p) => p.id === current) ?? list[0]

  function select(id: string) {
    const params = new URLSearchParams(window.location.search)
    params.set('project', id)
    navigate(`${window.location.pathname}?${params.toString()}`)
  }

  return <Page
    title="项目设置"
    subtitle="每个项目的派发默认值：执行者并发与指挥官单轮时限，留空跟随实例。"
    scroll={false}
    className="@container"
  >
    <div className="flex h-full min-h-0 flex-col @3xl:flex-row">
      <WorkspaceSidebar
        label="项目"
        summary={list.length > 0 ? `${list.length} 个` : undefined}
        expanded={listOpen}
        onToggle={() => setListOpen((v) => !v)}
        className="@3xl:w-[clamp(240px,26%,300px)]"
      >
        <nav aria-label="项目列表" className="zrcin-scroll min-h-0 flex-1 overflow-y-auto rounded-xl border border-hairline bg-card p-1.5">
          {list.map((project) => (
            <ListRow key={project.id} active={selected?.id === project.id} onClick={() => select(project.id)}>
              <span className="block truncate text-caption">{project.name}</span>
              <span className="zrcin-nums block truncate text-[11px] text-ink-3">{project.id}</span>
            </ListRow>
          ))}
        </nav>
      </WorkspaceSidebar>
      <div className="zrcin-scroll min-h-0 min-w-0 flex-1 overflow-y-auto pt-1 @3xl:pl-4">
        <div className={`mx-auto w-full max-w-[56rem] space-y-4 pb-4 ${pageGutter}`}>
          {index.error && (
            <Callout tone="destructive">
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                <span className="min-w-0 zrcin-break">项目设置读取失败：{index.error}</span>
                <button
                  type="button"
                  onClick={index.reload}
                  disabled={index.loading || index.refreshing}
                  className="text-info underline decoration-hairline underline-offset-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                >
                  {index.refreshing ? '重试中…' : '重试'}
                </button>
              </div>
            </Callout>
          )}
          {index.loading && !index.data && <Skeleton className="h-40 w-full rounded-xl" />}
          {index.data && list.length === 0 && (
            <EmptyState title="暂无项目" description="创建项目后，在这里调整它的派发默认值。" />
          )}
          {selected && index.data && (
            <ProjectSettingsCard
              key={selected.id}
              project={selected}
              defaults={{ max_runs: index.data.max_runs, round_timeout_seconds: index.data.round_timeout_seconds }}
              onSaved={index.reload}
              onDirty={onDirty}
            />
          )}
        </div>
      </div>
    </div>
  </Page>
}
