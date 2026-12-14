import { useEffect, useMemo } from 'react'
import { MessageSquare, Sparkles, UserRound } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, SkeletonList } from '@cyber/ui'
import { useIOAStream } from '@/lib/ioa-stream'
import {
  commanderConversation,
  operatorInboxKeys,
  type ConversationMessage,
  type ConversationSide,
} from '@/lib/commander-conversation'
import { markMessagesSeen } from '@/lib/operator-seen'
import { fmtTime } from '@/lib/format'

export const COMMANDER_NAME = '指挥官'
const OPERATOR_NAME = '操作员'

const STREAM_LABEL: Record<string, string> = {
  live: '实时接收',
  connecting: '连接中',
  reconnecting: '重新连接中',
  unavailable: '通信流不可用',
}

/** Where the conversation's stream stands, in the page header. */
export function ConversationStreamStatus() {
  const { status } = useIOAStream()
  return (
    <span
      className={`ml-auto whitespace-nowrap text-meta ${
        status === 'live' ? 'text-success' : status === 'unavailable' ? 'text-destructive' : 'text-ink-3'
      }`}
    >
      ● {STREAM_LABEL[status] ?? status}
    </span>
  )
}

/** The quiet identity mark the console uses for people: a role icon, no name glyph (UI DESIGN §11.5). */
function SpeakerMark({ side }: { side: ConversationSide }) {
  const Icon = side === 'operator' ? UserRound : Sparkles
  return (
    <span
      aria-hidden="true"
      className="flex h-7 w-7 shrink-0 items-center justify-center rounded-lg border border-hairline bg-surface-2 text-ink-3"
    >
      <Icon className="size-3.5" />
    </span>
  )
}

function MessageRow({ message }: { message: ConversationMessage }) {
  const outgoing = message.side === 'operator'
  return (
    <li
      role="listitem"
      data-conversation-side={message.side}
      className={`flex items-start gap-2.5 ${outgoing ? 'flex-row-reverse' : ''}`}
    >
      <SpeakerMark side={message.side} />
      <div className={`flex min-w-0 max-w-[85%] flex-col ${outgoing ? 'items-end' : 'items-start'}`}>
        <div className={`mb-1 flex items-center gap-2 text-meta text-ink-3 ${outgoing ? 'flex-row-reverse' : ''}`}>
          <span className="font-medium text-ink-2">{outgoing ? OPERATOR_NAME : COMMANDER_NAME}</span>
          <time dateTime={message.createdAt || undefined} className="zrcin-nums">
            {fmtTime(message.createdAt)}
          </time>
          {message.kindLabel && (
            <Badge size="sm" variant="outline">
              {message.kindLabel}
            </Badge>
          )}
        </div>
        <p
          dir="auto"
          className={`zrcin-break whitespace-pre-wrap rounded-lg px-3 py-2 text-ui leading-relaxed text-ink ${
            outgoing ? 'border border-primary/25 bg-primary/10' : 'border border-hairline bg-surface-2'
          }`}
        >
          {message.body}
        </p>
        {/* The position IOA can prove for the operator's own message; it says
            where the record stands, never that the commander read it. */}
        {outgoing && (
          <span
            className={`mt-1 text-meta ${message.status === 'undelivered' ? 'text-warning' : 'text-ink-3'}`}
            title={message.statusHint}
          >
            {message.statusLabel}
          </span>
        )}
      </div>
    </li>
  )
}

/**
 * The operator's conversation with the commander, read live off the project's
 * IOA projection (the communication stream the shell owns). It is the body of
 * the 会话 page's commander selection; the composer under it is the shell's.
 *
 * The page hands back how many messages are on screen (`onCount`) so its
 * stick-to-bottom follow can react to a new one, the same way it follows a
 * run's journal.
 */
export function CommanderConversation({
  projectID,
  onCount,
}: {
  projectID?: string
  onCount?: (count: number) => void
}) {
  const observed = useIOAStream()
  const messages = observed.data?.messages
  const participants = observed.data?.participants
  const thread = useMemo(() => commanderConversation(messages, participants), [messages, participants])
  const shown = useMemo(() => operatorInboxKeys(messages, participants).join('\n'), [messages, participants])
  const count = thread.length

  useEffect(() => {
    onCount?.(count)
  }, [count, onCount])
  // While the conversation is on screen, the messages addressed to the operator
  // count as shown. This is the one set the unread alert and the rail badge
  // read, so opening the conversation is what clears both.
  useEffect(() => {
    if (projectID && shown) markMessagesSeen(projectID, shown.split('\n'))
  }, [projectID, shown])

  if (observed.error && count === 0) {
    return (
      <div className="px-5 py-4">
        <Callout tone="destructive">
          <div className="flex flex-wrap items-center gap-2">
            <span className="zrcin-break">读取对话失败：{String(observed.error)}</span>
            <Button size="xs" variant="outline" onClick={() => observed.reload()}>
              重试
            </Button>
          </div>
        </Callout>
      </div>
    )
  }
  if (observed.loading && count === 0) {
    return (
      <div className="px-5 py-4" aria-busy="true">
        <SkeletonList count={4} />
      </div>
    )
  }
  if (count === 0) {
    return (
      <div className="px-5 py-4">
        <EmptyState
          compact
          icon={MessageSquare}
          title="还没有和指挥官的对话"
          description="在下方输入框给指挥官发第一条消息。"
        />
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-2.5 px-5 py-4">
      {observed.error && <Callout tone="warning">对话可能不完整：{String(observed.error)}</Callout>}
      <ol role="list" aria-label={`与${COMMANDER_NAME}的对话`} className="flex flex-col gap-3">
        {thread.map((message) => (
          <MessageRow key={message.key} message={message} />
        ))}
      </ol>
      <p role="status" aria-live="polite" className="sr-only">
        对话共 {count} 条，最新消息在底部
      </p>
    </div>
  )
}
