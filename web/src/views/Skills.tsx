import { useCallback, useMemo, useState } from 'react'
import { BookOpen } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList, StatusIndicator } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { SearchField } from '@/components/SearchField'
import { SkillLibrary } from '@/components/SkillLibrary'
import { api } from '@/lib/api'
import { NO_HOST_CATALOG, useAppsProject } from '@/lib/apps-project'
import { fmtTime } from '@/lib/format'
import { useLoad, type AsyncState } from '@/lib/hooks'
import type { RuntimeToolsResponse } from '@/lib/types'

/**
 * 技能页把两件事放在一起，但来源不同：技能库是实例目录里可上传、可删除的
 * 技能；宿主技能是运行中的默认宿主声明的 `/skill:` 命令，只读，按项目读取
 * （与「工具」tab 共用所选项目）。
 */
export function HostSkillsView({
  runtime,
  query,
  onQuery,
}: {
  runtime: AsyncState<RuntimeToolsResponse>
  query: string
  onQuery: (value: string) => void
}) {
  const skills = useMemo(() => {
    const text = query.trim().toLowerCase()
    return (runtime.data?.commands ?? []).filter((command) =>
      command.name.startsWith('/skill:') &&
      (!text || [command.name, command.description, command.usage].some(value => value?.toLowerCase().includes(text))),
    )
  }, [runtime.data, query])
  const connected = runtime.data?.state === 'connected'

  return (
    <Panel
      title="宿主技能"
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
          <p>运行中的默认宿主声明的 <span className="font-mono">/skill:</span> 命令。这里只读；要安装或删除技能，用上面的技能库。</p>
          {connected && (
            <p className="zrcin-break mt-1 font-mono text-meta leading-4 text-ink-3">
              {runtime.data?.agent_id} · {runtime.data?.provider || '未报告模型提供方'} / {runtime.data?.model || '未报告模型'} · {fmtTime(runtime.data?.checked_at)}
            </p>
          )}
        </div>
      </div>
      {runtime.data?.error && <div className="mb-3"><Callout tone="warning">{runtime.data.error}</Callout></div>}
      <div className="mb-3"><SearchField search value={query} onChange={onQuery} placeholder="搜索技能名称或说明" ariaLabel="搜索宿主技能" /></div>
      {runtime.loading ? (
        <SkeletonList count={3} />
      ) : skills.length > 0 ? (
        <div className="grid gap-2 md:grid-cols-2 2xl:grid-cols-3">
          {skills.map((skill) => (
            <article key={skill.name} className="zrcin-inset min-w-0 rounded-lg p-3">
              <div className="flex flex-wrap items-center gap-2">
                <h3 className="zrcin-break font-mono text-ui font-semibold leading-5 text-ink">{skill.name}</h3>
                <Badge size="sm" variant="muted">宿主声明</Badge>
              </div>
              {skill.description && (
                <p className="zrcin-break mt-1.5 whitespace-pre-wrap text-caption leading-relaxed text-ink-2">{skill.description}</p>
              )}
              {skill.usage && (
                <p className="zrcin-break mt-2 rounded-md bg-surface-2/70 px-2.5 py-2 font-mono text-meta leading-relaxed text-ink-3">{skill.usage}</p>
              )}
            </article>
          ))}
        </div>
      ) : (
        <EmptyState
          icon={BookOpen}
          title={query ? '没有匹配的技能' : connected ? '宿主未声明技能' : '暂时没有宿主目录'}
          description={query ? undefined : connected ? undefined : '宿主连接恢复后刷新。'}
          action={query ? <Button size="sm" variant="outline" onClick={() => onQuery('')}>清除搜索</Button> : undefined}
        />
      )}
    </Panel>
  )
}

export function Skills() {
  // 宿主目录按项目读取；没选项目时这一块只说去哪里选，不发请求。
  const [project] = useAppsProject()
  const runtime = useLoad(
    useCallback(() => (project ? api.runtimeTools(project) : Promise.resolve(NO_HOST_CATALOG)), [project]),
    [project],
  )
  const [query, setQuery] = useState('')
  return (
    <Page title="应用目录" meta="技能 · 实例技能库与宿主技能">
      <div className="space-y-4">
        <SkillLibrary />
        {project ? (
          <HostSkillsView runtime={runtime} query={query} onQuery={setQuery} />
        ) : (
          <Panel title="宿主技能">
            <p className="text-caption leading-relaxed text-ink-2">
              宿主声明的 <span className="font-mono">/skill:</span> 命令按项目读取。到「工具」tab 选一个项目，这里随之显示。
            </p>
          </Panel>
        )}
      </div>
    </Page>
  )
}
