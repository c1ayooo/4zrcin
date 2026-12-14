/**
 * Evidence is untrusted opaque text. Some evidence files carry a real HTTP
 * exchange (request line, headers, blank line, body); others carry the compact
 * one-line form an executor writes when it summarizes a probe:
 *
 *   GET /api/actuator -> HTTP/1.1 404 Not Found | Server: nginx | CT: text/plain
 *     body[133]: {"timestamp":"..."}\n\n
 *
 * and others again record the request as a note line above the captured
 * response, sometimes with a later observation of the same request:
 *
 *   # 采集时间 2026-12-12T06:02+08:00 外部直接访问 proxy.php（未登录）
 *   ## GET /proxy.php?url=http://172.18.0.3:8080/login  （从宿主机→10.0.181.144）
 *   HTTP/1.1 200 OK
 *   ...
 *   ## 同一请求命中内部 OA 登录页
 *   <title>深科OA办公系统 - 登录</title>
 *
 * This module turns those shapes into records the UI can lay out like Burp's
 * raw view. It never mutates evidence bytes: the summary form and the note form
 * say what they are instead of inventing wire bytes, and `null` means "not an
 * HTTP record" — callers must fall back to the plain <pre> rendering.
 *
 * Parsing is deliberately conservative. A body containing `HTTP/1.1` is not a
 * second message unless it is a line-start status line after a complete header
 * block; unknown summary keys are kept verbatim, never guessed into headers. A
 * line-start `##` splits the file into sections: a section whose heading is
 * `METHOD path` was recorded as a note line, anything else is a remark block
 * shown verbatim next to the messages (never dropped).
 */

export interface HTTPMessage {
  /** First line: "GET /x HTTP/1.1" or "HTTP/1.1 404 Not Found". */
  start: string
  /** Header order and duplicates are preserved; names keep their original case. */
  headers: Array<[string, string]>
  body: string
}

export interface HTTPExchange {
  request: HTTPMessage
  response?: HTTPMessage
  /** raw = full RFC-style packets; summary = one-line digest; note = `##` line. */
  mode: 'raw' | 'summary' | 'note'
  /** A leading `# ...` probe note (or the section heading), kept for context. */
  note?: string
  /** The trailing remark of a `## GET /x <remark>` line, recorded as written. */
  requestNote?: string
}

/** One parsed piece of an evidence file, in file order. */
export type HTTPRecord =
  | { kind: 'exchange'; exchange: HTTPExchange }
  | { kind: 'remark'; heading: string; text: string }

const METHOD = 'GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|TRACE|CONNECT'
const REQUEST_LINE = new RegExp(`^(${METHOD})\\s+(\\S+)\\s+(HTTP/\\d(?:\\.\\d)?)\\s*$`)
const STATUS_LINE = /^(HTTP\/\d(?:\.\d)?)\s+(\d{3})(?:\s+(.*))?$/
// reason 用 [^|] 限定，否则贪婪的 (.*) 会把后面的 header tail 一起吞掉。
const SUMMARY_LINE = new RegExp(
  `^(${METHOD})\\s+(\\S+)\\s+->\\s+(HTTP/\\d(?:\\.\\d)?)\\s+(\\d{3})(?:\\s+([^|]*?))?\\s*(?:\\|\\s*(.*))?$`,
)
const BODY_LINE = /^\s*body(?:\[\d+\])?\s*:\s?(.*)$/
// `## ` (but not `### `) is the section marker written by the operator.
const SECTION_LINE = /^##(?!#)\s*(.*)$/
const NOTE_REQUEST_LINE = new RegExp(`^(${METHOD})\\s+(\\S+)(?:\\s+(.*))?$`)

/** Map the executor's short header names to their HTTP names; keep others. */
function normalizeHeaderName(key: string): string {
  const k = key.trim()
  const known: Record<string, string> = {
    CT: 'Content-Type',
    CL: 'Content-Length',
    SA: 'Server',
    'X-Powered-By': 'X-Powered-By',
  }
  return known[k] ?? k
}

function parseHeaderTail(tail: string | undefined): Array<[string, string]> {
  if (!tail) return []
  const out: Array<[string, string]> = []
  for (const part of tail.split('|')) {
    const token = part.trim()
    if (!token) continue
    const at = token.indexOf(':')
    if (at <= 0) {
      // Unknown bare token (e.g. "XPad"): keep it as a value-less note rather
      // than inventing a header name for it.
      out.push([token, ''])
      continue
    }
    const name = normalizeHeaderName(token.slice(0, at))
    const value = token.slice(at + 1).trim()
    // Len is the observed byte count, not a wire header. Show it as a header
    // would be a false claim; keep the token with its value but under a name
    // that reads as a measurement.
    out.push([name === 'Len' ? '观察到的字节数（Len）' : name, value])
  }
  return out
}

function splitPackets(text: string): string[] {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  const starts: number[] = []
  lines.forEach((line, i) => {
    if (REQUEST_LINE.test(line) || STATUS_LINE.test(line)) starts.push(i)
  })
  if (starts.length === 0) return []
  const out: string[] = []
  starts.forEach((start, n) => {
    const end = starts[n + 1] ?? lines.length
    out.push(lines.slice(start, end).join('\n'))
  })
  return out
}

function parsePacket(packet: string, startOverride?: string): HTTPMessage | null {
  const lines = packet.split('\n')
  const start = startOverride ?? lines[0] ?? ''
  if (!startOverride && !REQUEST_LINE.test(start) && !STATUS_LINE.test(start)) return null
  const headers: Array<[string, string]> = []
  let i = startOverride ? 0 : 1
  for (; i < lines.length; i++) {
    const line = lines[i] ?? ''
    if (line === '') {
      i++
      break
    }
    const at = line.indexOf(':')
    if (at <= 0) return null
    headers.push([line.slice(0, at), line.slice(at + 1).trim()])
  }
  return { start, headers, body: lines.slice(i).join('\n') }
}

/** Parse every complete packet in `text`; an unparsable packet is not a message. */
function collectMessages(text: string): HTTPMessage[] {
  const packets = splitPackets(text)
  if (packets.length === 0) return []
  // Not `packets.map(parsePacket)`: map passes the index as a second argument,
  // which is parsePacket's start override.
  const parsed = packets.map((packet) => parsePacket(packet))
  if (parsed.some((m) => m === null)) return []
  return parsed as HTTPMessage[]
}

function pairMessages(messages: HTTPMessage[]): HTTPExchange[] {
  const exchanges: HTTPExchange[] = []
  for (let i = 0; i < messages.length; i++) {
    const m = messages[i]!
    if (REQUEST_LINE.test(m.start)) {
      const next = messages[i + 1]
      const paired = next && STATUS_LINE.test(next.start) ? next : undefined
      if (paired) i++
      exchanges.push({ request: m, response: paired, mode: 'raw' })
    } else {
      // Response-only evidence has no request line. Do not invent one; show the
      // response as the request slot's content with an explicit marker.
      exchanges.push({
        request: { start: '（证据未记录请求报文）', headers: [], body: '' },
        response: m,
        mode: 'raw',
      })
    }
  }
  return exchanges
}

function parseSummaryLine(line: string): {
  method: string
  path: string
  protocol: string
  status: string
  reason: string
  tail: string
} | null {
  if (SUMMARY_LINE.test(line) === false) return null
  const m = SUMMARY_LINE.exec(line)
  if (!m) return null
  return {
    method: m[1] ?? '',
    path: m[2] ?? '',
    protocol: m[3] ?? 'HTTP/1.1',
    status: m[4] ?? '',
    reason: m[5] ?? '',
    tail: m[6] ?? '',
  }
}

function parseSummary(text: string): HTTPExchange[] | null {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  const exchanges: HTTPExchange[] = []
  let note: string | undefined
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i] ?? ''
    const trimmed = line.trim()
    if (trimmed.startsWith('#')) {
      note = trimmed.slice(1).trim()
      continue
    }
    const head = parseSummaryLine(trimmed)
    if (!head) continue

    // Body runs until the next summary line or note. Strip the executor's
    // "body[nn]:" prefix, then restore literal \n for display only.
    const bodyLines: string[] = []
    let j = i + 1
    for (; j < lines.length; j++) {
      const next = lines[j] ?? ''
      if (parseSummaryLine(next.trim()) || next.trim().startsWith('#')) break
      bodyLines.push(next)
    }
    let body = bodyLines.join('\n')
    const first = BODY_LINE.exec(body)
    if (first) {
      body = (first[1] ?? '') + '\n' + body.slice(first[0].length).replace(/^\n/, '')
    }
    body = body.replace(/\\n/g, '\n').trimEnd()
    i = j - 1

    exchanges.push({
      request: {
        // The summary form records no request protocol. Say so instead of
        // writing a protocol the executor never observed.
        start: `${head.method} ${head.path}（摘要未记录请求协议）`,
        headers: [],
        body: '',
      },
      response: {
        start: `${head.protocol} ${head.status}${head.reason ? ' ' + head.reason : ''}`,
        headers: parseHeaderTail(head.tail),
        body,
      },
      mode: 'summary',
      note,
    })
    note = undefined
  }
  return exchanges.length > 0 ? exchanges : null
}

interface NoteRequest {
  method: string
  path: string
  protocol: string
  remark: string
}

/** `## GET /x HTTP/1.1 <remark>` or `## GET /x <remark>` as the operator wrote it. */
function parseNoteRequest(heading: string): NoteRequest | null {
  const m = NOTE_REQUEST_LINE.exec(heading)
  if (!m) return null
  const rest = (m[3] ?? '').trim()
  const [first = '', ...tail] = rest.split(/\s+/)
  const protocol = /^HTTP\/\d(?:\.\d)?$/.test(first) ? first : ''
  return {
    method: m[1] ?? '',
    path: m[2] ?? '',
    protocol,
    remark: protocol ? tail.join(' ').trim() : rest,
  }
}

function noteRequestMessage(req: NoteRequest): HTTPMessage {
  return {
    // The note line records method and path only; say so instead of writing a
    // protocol and headers the operator never observed.
    start: req.protocol
      ? `${req.method} ${req.path} ${req.protocol}`
      : `${req.method} ${req.path}（备注行未记录请求协议）`,
    headers: [],
    body: '',
  }
}

/**
 * Consume the `# ...` lines that precede a section's first message. Body lines
 * that happen to start with `#` (shell comments, markdown) stay in the body.
 */
function takeLeadingNotes(lines: string[]): { notes: string[]; rest: string[] } {
  const notes: string[] = []
  let i = 0
  for (; i < lines.length; i++) {
    const trimmed = (lines[i] ?? '').trim()
    if (trimmed === '') continue
    if (!/^#(?!#)/.test(trimmed)) break
    notes.push(trimmed.replace(/^#+\s*/, ''))
  }
  return { notes, rest: lines.slice(i) }
}

interface Section {
  heading: string
  lines: string[]
}

function splitSections(text: string): Section[] {
  const lines = text.replace(/\r\n?/g, '\n').split('\n')
  const sections: Section[] = []
  let current: Section = { heading: '', lines: [] }
  for (const line of lines) {
    const m = SECTION_LINE.exec(line)
    if (m) {
      sections.push(current)
      current = { heading: (m[1] ?? '').trim(), lines: [] }
      continue
    }
    current.lines.push(line)
  }
  sections.push(current)
  return sections
}

function joinNote(...parts: Array<string | undefined>): string | undefined {
  const text = parts.filter((p): p is string => !!p && p.trim() !== '').join(' · ')
  return text === '' ? undefined : text
}

function parseSectioned(text: string): HTTPRecord[] | null {
  const records: HTTPRecord[] = []
  let pendingNote: string | undefined
  for (const section of splitSections(text)) {
    const { notes, rest } = takeLeadingNotes(section.lines)
    const note = joinNote(pendingNote, notes.join(' · '))
    pendingNote = undefined
    const body = rest.join('\n')
    const request = parseNoteRequest(section.heading)
    const messages = collectMessages(body)

    if (request) {
      let response: HTTPMessage | undefined
      let requestMessage = noteRequestMessage(request)
      let consumed = 0
      if (messages.length > 0) {
        const first = messages[0]!
        if (STATUS_LINE.test(first.start)) {
          response = first
          consumed = 1
        }
      } else {
        // No status line: the section may still carry the request's own headers
        // and body. Parse them under the recorded start line.
        const at = rest.findIndex((l) => l.trim() !== '')
        const firstLine = at >= 0 ? rest[at] ?? '' : ''
        if (firstLine.includes(':')) {
          const parsed = parsePacket(rest.slice(at).join('\n'), requestMessage.start)
          if (parsed) requestMessage = parsed
        } else if (body.trim() !== '') {
          requestMessage = { ...requestMessage, body: body.trim() }
        }
      }
      records.push({
        kind: 'exchange',
        exchange: {
          request: requestMessage,
          response,
          mode: 'note',
          note,
          requestNote: request.remark || undefined,
        },
      })
      for (const exchange of pairMessages(messages.slice(consumed))) {
        records.push({ kind: 'exchange', exchange })
      }
      continue
    }

    if (messages.length > 0) {
      const exchanges = pairMessages(messages)
      if (exchanges[0]) exchanges[0].note = joinNote(note, exchanges[0].note)
      for (const exchange of exchanges) records.push({ kind: 'exchange', exchange })
      continue
    }

    const trimmed = body.trim()
    if (section.heading !== '' || trimmed !== '') {
      records.push({
        kind: 'remark',
        heading: section.heading,
        text: joinNote(note, trimmed) ?? '',
      })
    } else if (note) {
      // A note with no message after it yet belongs to the next section.
      pendingNote = note
    }
  }
  // Text with no HTTP message at all is not an HTTP record: the caller keeps
  // the original <pre> so the bytes stay visible exactly as written.
  if (!records.some((r) => r.kind === 'exchange')) return null
  return records
}

/**
 * Parse all exchanges in one evidence text. Summary form is tried first: its
 * marker (`-> HTTP/`) is unambiguous, while a raw body may itself contain
 * lines that look like request lines. Returns null for anything else.
 */
export function parseHTTPExchanges(text: string): HTTPRecord[] | null {
  if (!text || typeof text !== 'string') return null
  const summary = parseSummary(text)
  if (summary) return summary.map((exchange) => ({ kind: 'exchange', exchange }))
  return parseSectioned(text)
}
