// 执行会话的原生子会话卡片（web/src/console/）。列表来自节点上现成的
// 4zsubagentops 命名空间：注册表只跟踪在跑的实例，结束即离开列表，所以
// 这张卡片只在 run 还在跑时轮询——run 结束后不再刷新，最后一份快照就是
// 终局。停止一颗子会话是操作员的监督动作，先过确认，409 的节点原因原样上屏。

import { useState } from 'react'
import { OctagonX, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, Skeleton, useConfirm } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { fmtAgo } from '@/lib/format'
import type { Run, SubagentInstance } from '@/lib/types'

export function SubagentsCard({ run }: { run: Run }) {
  const running = run.status === 'running'
  const list = usePoll(
    () => api.runSubagents(run.id),
    running ? 5000 : 0,
    [run.id, running],
  )
  const [actionError, setActionError] = useState('')
  const [stopping, setStopping] = useState('')
  const confirm = useConfirm()

  async function stop(instance: SubagentInstance) {
    const name = instance.label?.trim() || instance.session_id
    if (
      !(await confirm({
        title: '停止子会话',
        description: `停止子会话「${name}」。它正在做的工作会被取消，父会话与已产出的证据不受影响。`,
        confirmLabel: '停止',
        destructive: true,
      }))
    ) {
      return
    }
    setActionError('')
    setStopping(instance.session_id)
    try {
      await api.stopRunSubagent(run.id, instance.session_id)
      list.reload()
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e))
    } finally {
      setStopping('')
    }
  }

  const instances = list.data?.instances ?? []

  return (
    <div className="card rounded-lg border border-hairline bg-card p-3.5">
      <div className="mb-1.5 flex items-center gap-2">
        <div className="zrcin-eyebrow">子会话</div>
        {running && (
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label="刷新子会话"
            onClick={list.reload}
            disabled={list.loading || list.refreshing}
          >
            <RefreshCw className={cn('h-3 w-3', list.refreshing && 'motion-safe:animate-spin')} />
          </Button>
        )}
        {!running && <span className="text-caption text-ink-3">运行已结束，不再刷新</span>}
        {instances.length > 0 && (
          <span className="zrcin-nums zrcin-mono ml-auto text-eyebrow text-ink-3">{instances.length}</span>
        )}
      </div>

      {list.error && (
        <Callout tone="destructive" className="mb-2">
          {list.error}
          <Button size="xs" variant="outline" className="ml-2" onClick={list.reload}>
            重试
          </Button>
        </Callout>
      )}
      {actionError && <Callout tone="destructive" className="mb-2">{actionError}</Callout>}

      {list.loading && (
        <div className="space-y-1.5" aria-busy="true">
          <Skeleton className="h-6 w-full" />
          <Skeleton className="h-6 w-3/4" />
        </div>
      )}

      {!list.loading && instances.length === 0 && (
        <p className="text-caption text-ink-3">没有在跑的子会话。</p>
      )}

      {instances.length > 0 && (
        <ul role="list" className="flex flex-col" aria-label="子会话">
          {instances.map((instance) => (
            <li
              key={instance.session_id}
              className="flex flex-wrap items-center gap-x-2.5 gap-y-1 border-t border-dashed border-hairline py-1.5 first:border-t-0"
            >
              <span className="zrcin-break min-w-0 text-ui text-ink-1">
                {instance.label?.trim() || instance.session_id}
              </span>
              {instance.mode && (
                <Badge size="sm" variant={instance.mode === 'sync' ? 'info' : 'secondary'}>
                  {instance.mode}
                </Badge>
              )}
              {instance.type && (
                <span className="zrcin-mono text-caption text-ink-3">{instance.type}</span>
              )}
              <span className="zrcin-break zrcin-mono min-w-0 text-caption text-ink-3">
                {instance.session_id}
              </span>
              {instance.started_at && (
                <span className="text-caption text-ink-3" title={instance.started_at}>
                  {fmtAgo(instance.started_at)}启动
                </span>
              )}
              <Button
                size="xs"
                variant="outline"
                className="ml-auto shrink-0"
                disabled={stopping === instance.session_id}
                onClick={() => void stop(instance)}
                aria-label={`停止子会话 ${instance.label?.trim() || instance.session_id}`}
              >
                <OctagonX className="h-3 w-3" aria-hidden="true" /> 停止
              </Button>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
