// Reading the console's native IOA conversation.
//
// The console model parses the delivery wrapper the harness puts around a
// peer-originated message before injecting it into a session conversation.
// The wrapper lives in the text the recipient's journal records:
//
//   <message origin="peer" time="…" sender="…" message_id="…">
//   [IOA source_session_id=… target_session_id=…]
//   body…
//   </message>
//
// The journal may cut a long delivery short (truncation marker, no closing
// tag), so the closing tag is optional; nothing else on the wire uses this
// shape, and a wrapper without `origin=` is not a delivery — text that merely
// starts with `<message ` stays verbatim.

export interface PeerDelivery {
  origin: string
  time: string
  sender: string
  messageId: string
  /** `[IOA …]` routing line, when the transport wrote one. */
  sourceSessionId: string
  targetSessionId: string
  body: string
}

export function parsePeerDelivery(text: string): PeerDelivery | null {
  if (!text.startsWith('<message ')) return null
  const close = text.indexOf('>', '<message '.length)
  if (close < 0) return null
  const attrs = new Map<string, string>()
  for (const [, key, value] of text.slice('<message '.length, close).matchAll(/([\w-]+)="([^"]*)"/g)) {
    attrs.set(key, value)
  }
  const origin = attrs.get('origin') ?? ''
  if (!origin) return null
  const rest = text.slice(close + 1).replace(/^\r?\n/, '')
  const delivery: PeerDelivery = {
    origin,
    time: attrs.get('time') ?? '',
    sender: attrs.get('sender') ?? '',
    messageId: attrs.get('message_id') ?? '',
    sourceSessionId: '',
    targetSessionId: '',
    body: rest,
  }
  const nl = rest.indexOf('\n')
  const first = (nl >= 0 ? rest.slice(0, nl) : rest).trim()
  const routing = /^\[IOA source_session_id=(\S*) target_session_id=(\S*)\]$/.exec(first)
  if (routing) {
    delivery.sourceSessionId = routing[1]
    delivery.targetSessionId = routing[2]
    delivery.body = nl >= 0 ? rest.slice(nl + 1) : ''
  }
  delivery.body = delivery.body.replace(/<\/message>\s*$/, '').trimEnd()
  return delivery
}

/** Keep every opaque id on screen short but still comparable. */
export function shortAddress(id: string, n = 10): string {
  if (!id) return '—'
  if (/^(?:pt_)?[a-z]+_[a-z2-7]{10}$/.test(id)) return id
  return id.length > n ? `${id.slice(0, n)}…` : id
}
