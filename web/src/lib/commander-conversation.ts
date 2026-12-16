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
import type { IOAProjectedMessage, IOAProjectedParticipant, SentMessage } from './types'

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
  /** The application event id when the projection carried one; an echo whose
   *  event id the thread already holds is the same record and folds away. */
  eventID?: string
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
        eventID: message.event_id?.trim() || undefined,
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

// ---------------------------------------------------------------------------
// 发送成功即回显。POST /api/directives 的回执里就有这条消息（sendOutgoing 返回
// 的行），通信流的投影随后才会带上同一条——回显让操作员在发送成功的一瞬看到
// 自己的话，而不是等一轮投影推送。两份是同一条记录：投影行的键是 ioa 传输 id
// （回执的 delivery_id），没有传输 id 时退回应用 id（回执的 id）。
// ---------------------------------------------------------------------------

/** The sent row the directive receipt carries, exactly as the API returned it. */
export type EchoedDirective = Pick<
  SentMessage,
  'id' | 'event_id' | 'text' | 'kind' | 'status' | 'created_at'
> & { delivery_id?: string }

/** The render key a projection row will carry for the same record. */
function echoKey(echo: EchoedDirective): string {
  return echo.delivery_id?.trim() || echo.id?.trim() || ''
}

/** Turn the receipt's row into a thread message the conversation can render. */
export function echoedConversationMessage(echo: EchoedDirective): ConversationMessage {
  const delivery = deliveryLabel(echo.status ?? '')
  const text = (echo.text ?? '').trim() !== '' ? echo.text : '（无正文）'
  return {
    key: echoKey(echo),
    side: OPERATOR_ID,
    body: text,
    createdAt: (echo.created_at ?? '').trim(),
    status: echo.status ?? '',
    statusLabel: delivery.label,
    statusHint: delivery.hint,
    kindLabel: conversationKindLabel((echo.kind ?? '').trim()),
  }
}

// 对话车道（4z）的回显：POST /api/commander/chat 的回执带 message_id（这条
// 消息的应用事件 id）与 run_id，但回执里没有整行记录——正文就是发出的原文，
// 这里用它造回显行；投影随后推来同一条（投影键是 ioa 传输 id），按事件 id
// 交还 durable 副本。

/** The optimistic row for one chat send: the message id the receipt carried. */
export function chatEchoConversationMessage(messageID: string, text: string): ConversationMessage {
  return {
    key: messageID,
    eventID: messageID,
    side: OPERATOR_ID,
    body: text.trim() !== '' ? text : '（无正文）',
    createdAt: new Date().toISOString(),
    // The delivery position is what the projection will say; until it arrives
    // this row claims only that the server accepted the record.
    status: '',
    statusLabel: '',
    statusHint: '',
    kindLabel: '',
  }
}

/**
 * Thread plus echoes, oldest first. An echo whose key — or whose application
 * event id — the projection already carries is dropped: the two are the same
 * record, so the row hands over to the durable copy instead of doubling.
 * The directive echo keys by the transport id and matches directly; the chat
 * echo only knows the event id, which the projection keeps beside its own key.
 */
export function mergeConversationEcho(
  thread: readonly ConversationMessage[],
  echoes: readonly ConversationMessage[],
): ConversationMessage[] {
  const seen = new Set<string>()
  for (const message of thread) {
    if (message.key) seen.add(message.key)
    if (message.eventID) seen.add(message.eventID)
  }
  const out = thread.slice()
  for (const echo of echoes) {
    if (!echo.key || seen.has(echo.key) || (echo.eventID && seen.has(echo.eventID))) continue
    if (echo.eventID) seen.add(echo.eventID)
    seen.add(echo.key)
    out.push(echo)
  }
  return out.sort((a, b) => {
    const atA = Date.parse(a.createdAt)
    const atB = Date.parse(b.createdAt)
    if (Number.isFinite(atA) && Number.isFinite(atB) && atA !== atB) return atA - atB
    return 0
  })
}

// ---------------------------------------------------------------------------
// 正文里的两样结构化东西：@ 意图引用与附件行。两者都只是消息文本的一部分——指挥官
// 读到的就是操作员发出的原文，这里只负责把原文读回成可点的东西。
// ---------------------------------------------------------------------------

/** The one line the composer writes for an uploaded file. */
export function attachmentLine(file: { id: string; name: string; size: number }): string {
  return `- ${file.name}（/api/files/${file.id}，${file.size} 字节）`
}

const FILE_LINE = /^- (.+)（\/api\/files\/(file_[a-z2-7]{7})，(\d+) 字节）$/

export type BodySegment =
  | { kind: 'text'; text: string }
  | { kind: 'mention'; id: string }
  | { kind: 'file'; id: string; name: string; size: number }

/** Split a message body into text, @ mentions and attachment lines. */
export function bodySegments(body: string): BodySegment[] {
  const out: BodySegment[] = []
  const pushText = (text: string) => {
    if (text) out.push({ kind: 'text', text })
  }
  const withMentions = (line: string) => {
    let last = 0
    for (const match of line.matchAll(/@(in_[a-z0-9]+)/g)) {
      const at = match.index!
      // "@in_x" must stand on its own: an id-like run inside a longer word is prose.
      if (at > 0 && !/[\s(（,，;；:：]/.test(line[at - 1])) continue
      const end = at + match[0].length
      if (end < line.length && /[A-Za-z0-9_]/.test(line[end])) continue
      pushText(line.slice(last, at))
      out.push({ kind: 'mention', id: match[1] })
      last = end
    }
    pushText(line.slice(last))
  }
  body.split('\n').forEach((line, index) => {
    const file = FILE_LINE.exec(line)
    if (file) {
      if (index > 0) pushText('\n')
      out.push({ kind: 'file', id: file[2], name: file[1], size: Number(file[3]) })
      return
    }
    withMentions(index === 0 ? line : '\n' + line)
  })
  return out
}

/** Assemble what is sent: the typed text, then one line per uploaded file. */
export function composeMessage(text: string, files: { id: string; name: string; size: number }[]): string {
  const body = text.trim()
  const lines = files.map(attachmentLine)
  if (!lines.length) return body
  return body ? `${body}\n\n${lines.join('\n')}` : lines.join('\n')
}

/** The "@…" the caret is in: where it starts and what was typed after it. */
export function mentionQuery(text: string, caret: number): { start: number; query: string } | null {
  const before = text.slice(0, caret)
  const at = before.lastIndexOf('@')
  if (at < 0) return null
  if (at > 0 && !/\s/.test(before[at - 1])) return null
  // The query runs until the caret: an id fragment, or a word of the title.
  const query = before.slice(at + 1)
  return /^\S*$/.test(query) ? { start: at, query } : null
}

/** Replace the "@…" at the caret with a chosen intent and put the caret after it. */
export function insertMention(text: string, caret: number, id: string): { text: string; caret: number } {
  const active = mentionQuery(text, caret)
  if (!active) return { text, caret }
  const token = `@${id} `
  return {
    text: text.slice(0, active.start) + token + text.slice(caret),
    caret: active.start + token.length,
  }
}
