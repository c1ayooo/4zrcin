import { Panel } from '@/components/Page'
import type { HTTPExchange, HTTPMessage, HTTPRecord } from '@/lib/http-raw'

/**
 * Burp-style raw view of the HTTP records parsed out of an evidence file.
 *
 * Evidence stays untrusted: start lines, headers and bodies are rendered as
 * text nodes, never markup. Both messages keep header order and duplicates.
 * A summary-mode or note-mode request has no recorded protocol/headers; the
 * parser leaves those empty and the label says so instead of inventing wire
 * bytes. `## <说明>` sections that are not messages are shown verbatim in their
 * file position — a second observation of the same request must not vanish.
 */
function Message({ title, message, note }: { title: string; message: HTTPMessage; note?: string }) {
  const headerText = [
    message.start,
    ...message.headers.map(([name, value]) => (value ? `${name}: ${value}` : name)),
  ].join('\n')
  return (
    <Panel title={title} bodyClassName="space-y-2">
      {note && <p className="zrcin-break text-caption leading-relaxed text-ink-3">{note}</p>}
      <pre className="zrcin-inset zrcin-break overflow-auto whitespace-pre rounded-lg p-3 font-mono text-meta leading-5 text-ink-2 [scrollbar-width:thin]">
        {headerText}
      </pre>
      <div className="zrcin-eyebrow text-ink-3">正文</div>
      <pre className="zrcin-inset zrcin-break max-h-[420px] overflow-auto whitespace-pre-wrap rounded-lg p-3 font-mono text-meta leading-5 text-ink-2 [scrollbar-width:thin]">
        {message.body || '（空正文）'}
      </pre>
    </Panel>
  )
}

function Exchange({ exchange }: { exchange: HTTPExchange }) {
  return (
    <div className="space-y-2">
      {exchange.mode === 'summary' && (
        <p className="text-caption leading-relaxed text-ink-3">
          执行者只记录了摘要：请求协议与请求头未落盘，下面按原文重建响应头与正文；原始字节未改动。
        </p>
      )}
      {exchange.mode === 'note' && (
        <p className="text-caption leading-relaxed text-ink-3">
          证据用「##」备注行记录了这次请求：方法与路径照录，协议与请求头未落盘；响应按原文展示。
        </p>
      )}
      {exchange.note && <p className="zrcin-mono text-meta leading-4 text-ink-3"># {exchange.note}</p>}
      <Message title="请求" message={exchange.request} note={exchange.requestNote} />
      {exchange.response && <Message title="响应" message={exchange.response} />}
    </div>
  )
}

export function HTTPExchangeView({ records }: { records: HTTPRecord[] }) {
  return (
    <div className="space-y-3" data-testid="http-exchange-view">
      {records.map((record, i) =>
        record.kind === 'exchange' ? (
          <Exchange key={i} exchange={record.exchange} />
        ) : (
          <Panel
            key={i}
            title={record.heading || '备注段'}
            bodyClassName="space-y-2"
            data-testid="http-remark"
          >
            <pre className="zrcin-inset zrcin-break max-h-[420px] overflow-auto whitespace-pre-wrap rounded-lg p-3 font-mono text-meta leading-5 text-ink-2 [scrollbar-width:thin]">
              {record.text || '（空段落）'}
            </pre>
          </Panel>
        ),
      )}
    </div>
  )
}
