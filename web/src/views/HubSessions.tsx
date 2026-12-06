// Hub 会话 tab: the instance Hub's session roster with this ledger's
// attribution (internal/api/hubadmin.go). The Hub serves every project on the
// instance, a ledger is one project's: a session with runs here names them, one
// without is marked 未知归属 and deletion stays the operator's call. Deleting
// is refused server-side while a live run of this project points at it.

import { useState } from 'react'
import { MessagesSquare, RefreshCw, Trash2 } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  EmptyState,
  SkeletonList,
  StatusIndicator,
  useConfirm,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { fmtAgo, statusLabel } from '@/lib/format'
import type { HubSessionInfo } from '@/lib/types'

const PAGE_LIMIT = 100

/** The 执行环境 → 会话 view: one Page, like the other tab bodies. */
export function HubSessions() {
  const [includeClosed, setIncludeClosed] = useState(false)
  // Pages beyond the first accumulate here; a reload (poll or manual) refetches
  // the first page and the operator re-extends if the tail still matters.
  const [extra, setExtra] = useState<HubSessionInfo[]>([])
  const [extraCursor, setExtraCursor] = useState('')
  const [loadingMore, setLoadingMore] = useState(false)
  const [actionError, setActionError] = useState('')
  const confirm = useConfirm()

  const list = usePoll(
    () => api.hubSessions({ limit: PAGE_LIMIT, include_closed: includeClosed }),
    8000,
    [includeClosed],
  )
  // Pages can overlap (a session shifts between pages while the operator is
  // reading), so the merged view dedupes by id: one row per session, always.
  const sessions = [...(list.data?.sessions ?? []), ...extra].filter(
    (session, index, all) => all.findIndex((other) => other.id === session.id) === index,
  )
  const nextCursor = extraCursor || list.data?.next_cursor || ''

  function resetTail() {
    setExtra([])
    setExtraCursor('')
  }

  async function loadMore() {
    if (!nextCursor || loadingMore) return
    setLoadingMore(true)
    setActionError('')
    try {
      const page = await api.hubSessions({
        limit: PAGE_LIMIT,
        include_closed: includeClosed,
        after_cursor: nextCursor,
      })
      setExtra((prev) => [...prev, ...(page.sessions ?? [])])
      setExtraCursor(page.next_cursor ?? '')
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoadingMore(false)
    }
  }

  async function remove(session: HubSessionInfo) {
    const label = session.title?.trim() || session.id
    if (
      !(await confirm({
        title: '删除 Hub 会话',
        description: `删除 Hub 上的会话「${label}」。会话历史不可恢复；本项目账本里的运行记录与证据不受影响。`,
        confirmLabel: '删除',
        destructive: true,
      }))
    ) {
      return
    }
    setActionError('')
    try {
      await api.deleteHubSession(session.id)
      setExtra((prev) => prev.filter((s) => s.id !== session.id))
      list.reload()
    } catch (e) {
      // 409 session_run_running arrives here with the server's own explanation:
      // a live run of this project still points at the session.
      setActionError(e instanceof Error ? e.message : String(e))
    }
  }

  return (
    <Page
      title="会话"
      subtitle="本机 Hub 上的全部会话；本项目账本认得的会话标出所属意图与运行。"
      actions={
        <>
          <Chip active={includeClosed} onClick={() => { setIncludeClosed(!includeClosed); resetTail() }}>
            含已关闭
          </Chip>
          <Button
            variant="outline"
            size="sm"
            onClick={() => { resetTail(); list.reload() }}
            disabled={list.loading || list.refreshing}
          >
            <RefreshCw className={cn('h-3.5 w-3.5', list.refreshing && 'motion-safe:animate-spin')} /> 刷新
          </Button>
        </>
      }
    >
      <div className="space-y-4 pb-6">
        {list.error && (
          <Callout tone="destructive">
            {list.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={list.reload}>
              重试
            </Button>
          </Callout>
        )}
        {actionError && <Callout tone="destructive">{actionError}</Callout>}

        {list.loading && (
          <Panel bodyClassName="p-4">
            <SkeletonList count={4} />
          </Panel>
        )}

        {!list.loading && sessions.length === 0 && (
          <Panel bodyClassName="p-0">
            <EmptyState
              icon={MessagesSquare}
              title="Hub 上没有会话"
              description={
                includeClosed
                  ? '列表为空：本机 Hub 还没有建立任何会话。'
                  : '当前没有打开的会话；切到「含已关闭」查看全部。'
              }
            />
          </Panel>
        )}

        {sessions.length > 0 && (
          <Panel
            title="Hub 会话"
            extra={<span className="zrcin-nums font-mono text-eyebrow text-ink-3">{sessions.length} 个</span>}
            bodyClassName="p-0"
          >
            <ul role="list" className="divide-y divide-hairline" aria-label="Hub 会话">
              {sessions.map((session) => (
                <HubSessionRow key={session.id} session={session} onDelete={() => void remove(session)} />
              ))}
            </ul>
            <p role="status" aria-live="polite" className="sr-only">
              Hub 会话共 {sessions.length} 个
            </p>
          </Panel>
        )}

        {nextCursor && (
          <div className="flex justify-center">
            <Button variant="ghost" size="sm" onClick={() => void loadMore()} disabled={loadingMore}>
              继续加载
            </Button>
          </div>
        )}
      </div>
    </Page>
  )
}

function HubSessionRow({ session, onDelete }: { session: HubSessionInfo; onDelete: () => void }) {
  return (
    <li className="px-2.5 py-2.5 transition-colors hover:bg-surface-2">
      <div className="flex items-start gap-2.5">
        <MessagesSquare className="mt-1 h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="zrcin-break min-w-0 text-ui font-medium text-ink">
              {session.title?.trim() || '未命名会话'}
            </span>
            {session.running && <StatusIndicator compact status="running" label="运行中" />}
            {session.state === 'closed' && <Badge size="sm" variant="muted">已关闭</Badge>}
            {session.archived && <Badge size="sm" variant="secondary">已归档</Badge>}
            {session.attribution === 'unknown' && (
              <Badge size="sm" variant="warning">未知归属</Badge>
            )}
          </div>
          <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-caption text-ink-3">
            <span className="zrcin-break zrcin-mono">{session.id}</span>
            {session.node_id && <span className="zrcin-mono">节点 {session.node_id}</span>}
            {session.agent_name && <span className="zrcin-mono">{session.agent_name}</span>}
            {session.updated_at && <span title={session.updated_at}>{fmtAgo(session.updated_at)}更新</span>}
          </div>
          {session.attribution === 'project' && session.runs.length > 0 && (
            <div className="mt-1 flex flex-wrap gap-x-3 gap-y-0.5 text-caption text-ink-2">
              {session.runs.map((run) => (
                <span key={run.run_id} className="zrcin-break zrcin-mono">
                  意图 {run.intent_id} · run {run.run_id} · {statusLabel(run.status)}
                </span>
              ))}
            </div>
          )}
        </div>
        <Button
          size="xs"
          variant="outline"
          className="shrink-0"
          onClick={onDelete}
          aria-label={`删除会话 ${session.title?.trim() || session.id}`}
        >
          <Trash2 className="h-3 w-3" aria-hidden="true" /> 删除
        </Button>
      </div>
    </li>
  )
}
