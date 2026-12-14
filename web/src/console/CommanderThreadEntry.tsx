import { useMemo } from 'react'
import { useIOAStream } from '@/lib/ioa-stream'
import { operatorInboxKeys, unseenForOperator } from '@/lib/commander-conversation'
import { PHASE_LABEL, isPhaseActive, phaseDetail, phaseOf } from '@/lib/decider'
import { useSeenMessageIDs } from '@/lib/operator-seen'
import type { BoardResponse } from '@/lib/types'

/**
 * The commander's card in the 会话 list: how the decider is doing right now
 * and how many messages addressed to the operator have not been shown yet.
 * Selecting it opens the conversation (`CommanderConversation`).
 *
 * The phase comes from the board the shell already polls — no extra request —
 * and the unread count reads the same seen set as the global alert, so the two
 * cannot disagree.
 */
export function CommanderThreadEntry({
  projectID,
  board,
  selected,
  onOpen,
}: {
  projectID?: string
  board?: BoardResponse
  selected: boolean
  onOpen: () => void
}) {
  const { data } = useIOAStream()
  const keys = useMemo(
    () => operatorInboxKeys(data?.messages, data?.participants),
    [data?.messages, data?.participants],
  )
  const seen = useSeenMessageIDs(projectID ?? '')
  const unread = useMemo(() => unseenForOperator(keys, new Set(seen)), [keys, seen])

  const dec = board?.decider
  const phase = phaseOf(dec)
  const dot = isPhaseActive(phase)
    ? 'bg-info'
    : phase === 'paused'
      ? 'bg-warning'
      : phase === 'blocked'
        ? 'bg-caution'
        : 'bg-ink-3'
  const detail = phaseDetail(dec)

  return (
    <div data-testid="console-commander-card" className="mb-1 rounded-md border border-hairline bg-card">
      <div className="flex items-center gap-1.5 px-2.5 pb-0.5 pt-1.5">
        <span className={`h-2 w-2 flex-none rounded-full ${dot}`} aria-hidden="true" />
        <span className="truncate text-ui font-medium text-ink-1">指挥官</span>
        {unread > 0 && (
          <span
            className="zrcin-nums ml-auto shrink-0 rounded-full bg-primary/12 px-2 py-px text-meta font-semibold text-primary"
            aria-label={`${unread} 条未读`}
          >
            {unread}
          </span>
        )}
      </div>
      <button
        type="button"
        onClick={onOpen}
        className={`w-full rounded-md px-2.5 py-1.5 text-left transition-colors ${
          selected ? 'bg-surface-3 zrcin-selected' : 'hover:bg-surface-2'
        }`}
      >
        <div className="truncate text-meta text-ink-2">对话 · {board ? (PHASE_LABEL[phase] ?? phase) : '等待状态'}</div>
        <div className="truncate text-meta text-ink-3" title={detail}>
          {detail}
        </div>
      </button>
    </div>
  )
}
