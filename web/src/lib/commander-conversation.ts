// The operator's thread with the commander, read off the project IOA projection.
//
// IOA is the message store. A directive sent from the console and a message the
// commander addresses to the operator are both IOA records; the hub projects
// them onto the project's participants and the console reads that projection
// through the communication stream. This module is the pure part of the view on
// the 会话 page: which records belong to the thread, the body without its
// addressing header, the delivery position IOA can prove, and the count of
// messages to the operator the operator has not been shown. Nothing here
// invents an endpoint — an address the projection did not resolve stays out of
// the thread.
//
// The addressing-header reader is ported from the Saker console (kksty/saker,
// web/src/lib/ioa.ts, AGPL-3.0), the kernel this control plane is built on: it
// reads the same header forms the control plane writes.
import type { IOAProjectedMessage, IOAProjectedParticipant } from './types'

/** The commander's participant id; reserved, and stable across its sessions. */
export const COMMANDER_ID = 'commander'
/** The person at the console: an address, not a session. */
export const OPERATOR_ID = 'operator'

// Every addressing line the control plane puts in front of an injected message,
// one line followed by the body:
//   [collab] from=… to=… kind=… message_id=…   (harness peer messages)
//   [消息] from=… kind=… message_id=…          (console delivery)
//   [机械通知] fact=… vN message_id=…          (ledger notice, no sender)
// A row the control plane put back on the queue is prefixed with `[重投] `.
const COLLAB_PREFIX = '[collab]'
const INBOX_PREFIX = '[消息]'
const NOTICE_PREFIX = '[机械通知]'
const REDELIVERY_PREFIX = '[重投] '

/** One parsed addressing header. */
export interface AddressingHeader {
  from: string
  to: string
  kind: string
  messageId: string
  inReplyTo: string
}

/** `from=`/`to=` may carry a Chinese origin note in full-width parens. */
function stripOriginNote(value: string): string {
  return value.replace(/（[^）]*）$/, '')
}

function scanHeaderFields(line: string): Map<string, string> {
  const fields = new Map<string, string>()
  for (const token of line.split(/[ \t]+/)) {
    const eq = token.indexOf('=')
    if (eq <= 0) continue
    fields.set(token.slice(0, eq), token.slice(eq + 1))
  }
  return fields
}

/**
 * Split one record's text into its addressing header and the body the
 * recipient actually got. Text without a recognised header — or with a marker
 * that is somebody else's — comes back verbatim with no header.
 */
export function splitAddressingHeader(text: string): { header: AddressingHeader | null; body: string } {
  let rest = text
  if (rest.startsWith(REDELIVERY_PREFIX)) rest = rest.slice(REDELIVERY_PREFIX.length)
  const form = rest.startsWith(COLLAB_PREFIX)
    ? 'collab'
    : rest.startsWith(INBOX_PREFIX)
      ? 'inbox'
      : rest.startsWith(NOTICE_PREFIX)
        ? 'notice'
        : ''
  if (!form) return { header: null, body: text }
  const prefix = form === 'collab' ? COLLAB_PREFIX : form === 'inbox' ? INBOX_PREFIX : NOTICE_PREFIX
  const newline = rest.indexOf('\n')
  const line = (newline >= 0 ? rest.slice(0, newline) : rest).slice(prefix.length).replace(/\r$/, '')
  const body = newline >= 0 ? rest.slice(newline + 1) : ''
  const fields = scanHeaderFields(line.trim())
  const header: AddressingHeader = {
    from: '',
    to: '',
    kind: fields.get('kind') ?? '',
    messageId: fields.get('message_id') ?? '',
    inReplyTo: fields.get('in_reply_to') ?? '',
  }
  if (form === 'notice') {
    // A notice without its fact pointer is not ours; keep the text intact.
    if (!fields.get('fact') && !header.messageId) return { header: null, body: text }
  } else {
    header.from = stripOriginNote(fields.get('from') ?? '')
    if (form === 'collab') header.to = stripOriginNote(fields.get('to') ?? '')
    // A header with no recognised field is somebody else's marker, not ours;
    // keep the text intact rather than silently eating its first line.
    if (!header.from && !header.to && !header.kind && !header.messageId) return { header: null, body: text }
  }
  return { header, body }
}

/** Who is speaking. The operator's own messages sit on the right. */
export type ConversationSide = typeof OPERATOR_ID | typeof COMMANDER_ID

export interface ConversationMessage {
  /** Stable render key: the IOA message id, else the application event id. */
  key: string
  side: ConversationSide
  /** The body as its recipient got it; a stated placeholder when IOA carries none. */
  body: string
  createdAt: string
  /** The delivery position IOA proves for the operator's own message. */
  status: string
  statusLabel: string
  statusHint: string
  /** A marker for the kinds that read as more than plain speech; '' otherwise. */
  kindLabel: string
}

/**
 * The marker a message kind gets. `say` and `directive` are plain speech and
 * get none; a kind this console does not name is shown as written rather than
 * guessed at.
 */
export function conversationKindLabel(kind: string): string {
  switch (kind) {
    case 'say':
    case 'directive':
      return ''
    case 'escalation':
      return '直发上报'
    case 'instruction':
      return '指令变更'
    case 'question':
      return '提问'
    case 'update':
      return '进展更新'
    case 'result':
      return '结果回传'
    case 'note':
      return '备注'
    // The operator-request round-trip is a control-plane message: the console
    // says what happened instead of the raw kind token.
    case 'operator_request_resolved':
      return '请求处理结果'
    case 'fact_notice':
      return '共享发现'
    default:
      return kind
  }
}

/** The delivery position as one label and the sentence that explains it. */
export function deliveryLabel(status: string): { label: string; hint: string } {
  switch (status) {
    case 'delivered':
      return { label: '收件箱已接收', hint: '创建时指挥官正在运行，harness 已把它交给指挥官的收件箱' }
    case 'saved':
      return { label: 'IOA 已保存', hint: '创建时指挥官不在运行，下一次运行才开始读' }
    case 'undelivered':
      return { label: '未送达', hint: '收件地址解析不出参与者，没有进入任何收件箱' }
    default:
      return { label: status || '—', hint: 'IOA 记录的投递状态' }
  }
}

/**
 * Resolve one end of a message to the operator or the commander. The
 * participant map and the two protocol address constants are the only sources;
 * '' means the address is somebody else or was not resolved.
 */
function sideOf(id: string | undefined, participants: Record<string, IOAProjectedParticipant>): ConversationSide | '' {
  const value = (id ?? '').trim()
  if (!value) return ''
  if (value === OPERATOR_ID) return OPERATOR_ID
  if (value === COMMANDER_ID) return COMMANDER_ID
  const kind = participants[value]?.kind
  if (kind === OPERATOR_ID) return OPERATOR_ID
  if (kind === COMMANDER_ID) return COMMANDER_ID
  return ''
}

function createdAtMs(value?: string): number | undefined {
  const raw = (value ?? '').trim()
  if (!raw) return undefined
  const ms = Date.parse(raw)
  return Number.isFinite(ms) ? ms : undefined
}

/**
 * The thread, oldest first: every message between the operator and the
 * commander, in either direction. A record without a parseable `created_at`
 * keeps its place in the observed array; the sort is stable, so equal
 * timestamps also keep the order IOA reported.
 */
export function commanderConversation(
  messages: readonly IOAProjectedMessage[] | undefined,
  participants: Record<string, IOAProjectedParticipant> = {},
): ConversationMessage[] {
  return (messages ?? [])
    .map((message, index) => ({ message, index, at: createdAtMs(message.created_at) }))
    .sort((a, b) => {
      if (a.at !== undefined && b.at !== undefined && a.at !== b.at) return a.at - b.at
      return a.index - b.index
    })
    .map(({ message }) => message)
    .flatMap((message, order) => {
      // A message the control plane injected carries its addressing prelude in
      // the IOA text; that is metadata, and its `from=` names the sender when
      // the projection had no participant for the source session.
      const { header, body } = splitAddressingHeader(message.text ?? '')
      const from = sideOf(message.from, participants) || sideOf(header?.from, participants)
      const to = sideOf(message.to, participants) || sideOf(header?.to, participants)
      if (!(from === OPERATOR_ID && to === COMMANDER_ID) && !(from === COMMANDER_ID && to === OPERATOR_ID)) {
        return []
      }
      const delivery = deliveryLabel(message.status)
      const text = body.trim() !== '' ? body : '（无正文）'
      return [{
        key: message.ioa_message_id?.trim() || message.event_id?.trim() || `conversation-row-${order}`,
        side: from,
        body: text,
        createdAt: (message.created_at ?? '').trim(),
        status: message.status,
        statusLabel: delivery.label,
        statusHint: delivery.hint,
        kindLabel: conversationKindLabel((message.kind ?? '').trim()),
      }]
    })
}

/**
 * The keys of every message addressed to the operator, whatever its sender:
 * this is the set the unread alert counts, and the one the commander
 * conversation marks as shown when it is on screen.
 */
export function operatorInboxKeys(
  messages: readonly IOAProjectedMessage[] | undefined,
  participants: Record<string, IOAProjectedParticipant> = {},
): string[] {
  const keys: string[] = []
  for (const message of messages ?? []) {
    const { header } = splitAddressingHeader(message.text ?? '')
    if (sideOf(message.to, participants) !== OPERATOR_ID && sideOf(header?.to, participants) !== OPERATOR_ID) continue
    const key = message.ioa_message_id?.trim() || message.event_id?.trim()
    if (key) keys.push(key)
  }
  return keys
}

/** How many messages to the operator are not in the seen set. */
export function unseenForOperator(keys: readonly string[], seen: ReadonlySet<string>): number {
  let count = 0
  for (const key of keys) if (!seen.has(key)) count += 1
  return count
}
