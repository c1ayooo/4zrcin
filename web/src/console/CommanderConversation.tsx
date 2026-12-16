import { Fragment, useEffect, useMemo, useRef, useState } from 'react'
import { AlertTriangle, Check, Clock, MessageSquare, Paperclip, Sparkles, UserRound } from 'lucide-react'
import { Button, Callout, EmptyState, SkeletonList } from '@cyber/ui'
import { useIOAStream } from '@/lib/ioa-stream'
import { api } from '@/lib/api'
import {
  bodySegments,
  commanderConversation,
  mergeConversationEcho,
  operatorInboxKeys,
  type ConversationMessage,
  type ConversationSide,
} from '@/lib/commander-conversation'
import { foldRound, roundIndex } from '@/lib/commander-round'
import { markMessagesSeen } from '@/lib/operator-seen'
import { fmtBytes, fmtTime } from '@/lib/format'
import type { Event, Run } from '@/lib/types'

export const COMMANDER_NAME = '指挥官'

const STREAM_LABEL: Record<string, string> = {
  connecting: '连接中',
  reconnecting: '重新连接中',
  unavailable: '通信流不可用',
}

/** Where the conversation's stream stands. Live is the normal state and says nothing. */
export function ConversationStreamStatus() {
  const { status } = useIOAStream()
  if (status === 'live') return null
  return (
    <span className={`whitespace-nowrap text-meta ${status === 'unavailable' ? 'text-destructive' : 'text-ink-3'}`}>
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

function Mention({ id, onOpen }: { id: string; onOpen?: (id: string) => void }) {
  const inner = <span className="font-mono">{`@${id}`}</span>
  if (!onOpen) return <span className="rounded-md bg-surface-3 px-1 text-primary">{inner}</span>
  return (
    <button
      type="button"
      onClick={() => onOpen(id)}
      title="打开这个意图"
      className="rounded-md bg-surface-3 px-1 text-primary transition-colors hover:bg-surface-2 hover:text-ink-1"
    >
      {inner}
    </button>
  )
}

function FileRef({ id, name, size }: { id: string; name: string; size: number }) {
  return (
    <a
      href={api.fileContentURL(id)}
      className="my-1 flex w-fit max-w-full items-center gap-1 rounded-md border border-hairline bg-surface-1 px-2 py-1 text-meta text-ink-2 transition-colors hover:bg-surface-2"
    >
      <Paperclip className="size-3.5 shrink-0" aria-hidden="true" />
      <span className="zrcin-break min-w-0 flex-1">{name}</span>
      <span className="zrcin-nums flex-none text-ink-3">{fmtBytes(size)}</span>
    </a>
  )
}

function MessageRow({
  message,
  showMeta,
  onOpenIntent,
}: {
  message: ConversationMessage
  showMeta: boolean
  onOpenIntent?: (id: string) => void
}) {
  const outgoing = message.side === 'operator'
  const Delivery = message.status === 'delivered' ? Check : message.status === 'saved' ? Clock : null
  return (
    <li
      role="listitem"
      data-conversation-side={message.side}
      className={`flex items-end gap-2 ${outgoing ? 'flex-row-reverse' : ''}`}
    >
      <SpeakerMark side={message.side} />
      <div className={`flex min-w-0 max-w-[min(85%,44rem)] flex-col gap-1 ${outgoing ? 'items-end' : 'items-start'}`}>
        {message.kindLabel && <span className="text-meta text-ink-3">{message.kindLabel}</span>}
        <div
          dir="auto"
          className={`zrcin-break whitespace-pre-wrap rounded-xl px-3 py-2 text-ui leading-relaxed text-ink ${
            outgoing ? 'rounded-br-md bg-primary/10' : 'rounded-bl-md border border-hairline bg-surface-2'
          }`}
        >
          {bodySegments(message.body).map((segment, index) => {
            if (segment.kind === 'mention') return <Mention key={index} id={segment.id} onOpen={onOpenIntent} />
            if (segment.kind === 'file') return <FileRef key={index} id={segment.id} name={segment.name} size={segment.size} />
            return segment.text
          })}
        </div>
        {showMeta && (
          <div className={`flex items-center gap-1 text-meta text-ink-3 ${outgoing ? 'flex-row-reverse' : ''}`}>
            <time dateTime={message.createdAt || undefined} className="zrcin-nums">
              {fmtTime(message.createdAt)}
            </time>
            {/* The position IOA can prove for the operator's own message; it says
                where the record stands, never that the commander read it. */}
            {Delivery && <Delivery className="size-3" aria-label={message.statusLabel} />}
            {message.status === 'undelivered' && (
              <span className="inline-flex items-center gap-1 text-warning">
                <AlertTriangle className="size-3" aria-hidden="true" />
                {message.statusLabel}
              </span>
            )}
          </div>
        )}
      </div>
    </li>
  )
}

/** Three dots while the round has started and nothing has streamed yet. */
function TypingDots() {
  return (
    <span className="inline-flex items-center gap-1" aria-hidden="true">
      {[0, 1, 2].map((dot) => (
        <span
          key={dot}
          className="h-1.5 w-1.5 rounded-full bg-ink-3 motion-safe:animate-pulse"
          style={{ animationDelay: `${dot * 160}ms` }}
        />
      ))}
    </span>
  )
}

/**
 * The commander's round as it happens: its reasoning and text streaming in,
 * then folded to one line once the round settles. A streamed paragraph is what
 * the model typed, not a conclusion; the reply is the message the commander
 * actually sent, which the thread renders as its own row.
 */
export function RoundRow({ run, events }: { run: Run; events: readonly Event[] }) {
  const view = useMemo(() => foldRound(events), [events])
  const running = run.status === 'running'
  const [open, setOpen] = useState(false)
  const streamBox = useRef<HTMLDivElement>(null)
  const hasProcess = view.reasoning.length > 0 || view.text.length > 0
  const showingText = view.text.length > 0

  // Keep the newest line of the stream in view while the round runs.
  useEffect(() => {
    if (!running) return
    const el = streamBox.current
    if (el) el.scrollTop = el.scrollHeight
  }, [view.chars, running])

  if (!running && !open) {
    // Settled with a reply: the reply row says it; the process stays one click away.
    if (view.replied) {
      return hasProcess ? (
        <li data-round-status={run.status} className="pl-9">
          <Button size="xs" variant="ghost" className="text-meta text-ink-3" onClick={() => setOpen(true)}>
            思考过程
          </Button>
        </li>
      ) : null
    }
    const failed = run.status === 'failed' || run.status === 'canceled'
    return (
      <li data-round-status={run.status} className="flex items-center gap-2 pl-9 text-meta text-ink-3">
        <span>
          {failed
            ? `这一轮${run.status === 'canceled' ? '被取消' : '出错'}${run.stop_reason ? `：${run.stop_reason}` : ''}`
            : '这一轮没有回复'}
        </span>
        {hasProcess && (
          <Button size="xs" variant="ghost" className="text-meta text-ink-3" onClick={() => setOpen(true)}>
            过程
          </Button>
        )}
      </li>
    )
  }

  return (
    <li data-round-status={run.status} className="flex items-end gap-2">
      <SpeakerMark side="commander" />
      <div className="flex min-w-0 max-w-[min(85%,44rem)] flex-col gap-1">
        <div className="min-w-0 rounded-bl-md border border-hairline bg-surface-2 px-3 py-2 text-ui">
          <div className="flex items-center gap-2 text-meta text-ink-3">
            {running && view.chars === 0 && <TypingDots />}
            <span className="zrcin-break min-w-0 flex-1 truncate">{running ? view.lastAction || '思考中' : '这一轮的过程'}</span>
          </div>
          {view.reasoning.length > 0 && (
            <div
              ref={running && !showingText ? streamBox : undefined}
              className={`zrcin-break mt-2 whitespace-pre-wrap text-ink-3 ${running ? 'max-h-40 overflow-y-auto' : ''}`}
            >
              {view.reasoning.join('\n\n')}
            </div>
          )}
          {showingText && (
            <div
              ref={running ? streamBox : undefined}
              className={`zrcin-break mt-2 max-h-60 overflow-y-auto whitespace-pre-wrap text-ink`}
            >
              {view.text.join('\n\n')}
              {running && (
                <span className="ml-0.5 inline-block h-3.5 w-px translate-y-0.5 bg-ink-2 motion-safe:animate-pulse" aria-hidden="true" />
              )}
            </div>
          )}
          {!running && (
            <Button size="xs" variant="ghost" className="mt-1 text-meta text-ink-3" onClick={() => setOpen(false)}>
              收起
            </Button>
          )}
        </div>
      </div>
    </li>
  )
}

/**
 * The operator's conversation with the commander, read live off the project's
 * IOA projection (the communication stream the shell owns). The commander's
 * latest round sits in the thread where it started.
 *
 * The page hands back how much is on screen (`onCount`) so its stick-to-bottom
 * follow can react to a new message or to the stream growing, the same way it
 * follows a run's journal.
 */
export function CommanderConversation({
  projectID,
  round,
  echoed,
  onCount,
  onOpenIntent,
}: {
  projectID?: string
  /** The commander's latest round, when the thread should show it. */
  round?: { run: Run; events: readonly Event[] } | null
  /** 发送成功即回显的行：投影推来同一条后按消息 id 交还给 durable 副本。 */
  echoed?: ConversationMessage[]
  onCount?: (count: number) => void
  onOpenIntent?: (intentID: string) => void
}) {
  const observed = useIOAStream()
  const messages = observed.data?.messages
  const participants = observed.data?.participants
  const projected = useMemo(() => commanderConversation(messages, participants), [messages, participants])
  const thread = useMemo(() => mergeConversationEcho(projected, echoed ?? []), [projected, echoed])
  const shown = useMemo(() => operatorInboxKeys(messages, participants).join('\n'), [messages, participants])
  const roundChars = useMemo(() => (round ? foldRound(round.events).chars : 0), [round])
  const count = thread.length + roundChars
  const at = round ? roundIndex(thread.map((message) => message.createdAt), round.run.started_at) : thread.length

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
      <div className="px-4 py-4">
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
      <div className="px-4 py-4" aria-busy="true">
        <SkeletonList count={4} />
      </div>
    )
  }
  if (count === 0) {
    return (
      <div className="px-4 py-4">
        <EmptyState compact icon={MessageSquare} title="还没有和指挥官的对话" description="在下方输入框发第一条消息。" />
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-3 px-4 py-4">
      {observed.error && <Callout tone="warning">对话可能不完整：{String(observed.error)}</Callout>}
      <ol role="list" aria-label={`与${COMMANDER_NAME}的对话`} className="flex flex-col gap-2">
        {thread.map((message, index) => (
          <Fragment key={message.key}>
            {index === at && round && <RoundRow run={round.run} events={round.events} />}
            <MessageRow
              message={message}
              showMeta={thread[index + 1]?.side !== message.side}
              onOpenIntent={onOpenIntent}
            />
          </Fragment>
        ))}
        {at >= thread.length && round && <RoundRow run={round.run} events={round.events} />}
      </ol>
    </div>
  )
}
