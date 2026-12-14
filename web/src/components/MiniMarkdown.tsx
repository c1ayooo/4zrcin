import { Fragment } from 'react'

/** Split one pipe-table row into trimmed cells; leading and trailing pipes are
 *  optional (GFM allows `a | b`). */
function tableCells(line: string): string[] {
  const trimmed = line.trim()
  if (!trimmed.includes('|')) return []
  return trimmed.replace(/^\|/, '').replace(/\|$/, '').split('|').map((cell) => cell.trim())
}

/** A delimiter row is made only of `---` cells, optionally with alignment
 *  colons. Anything else keeps the line as paragraph text. */
function isTableDelimiter(cells: string[]): boolean {
  return cells.length > 0 && cells.every((cell) => /^:?-{3,}:?$/.test(cell))
}

/**
 * A deliberately small markdown reader for report files: headings, list items,
 * fenced code (with the fence language shown as a corner label), quotes,
 * pipe tables and paragraphs, plus the three inline markers (**bold**, `code`,
 * [links](…)).
 * Output is React text nodes and elements only — never raw HTML — so a report
 * written by a model cannot inject markup into the console.
 *
 * Links are split by destination: an `onLink` callback turns non-http targets
 * (the report's own `evidence/…` copies) into buttons the host can route into
 * its evidence preview; without one they stay literal text, exactly as before.
 * `javascript:` and friends never become interactive in either mode.
 */
export function MiniMarkdown({ text, onLink }: { text: string; onLink?: (href: string) => void }) {
  const src = text.split(/\r?\n/)
  const out: React.ReactNode[] = []
  let list: { ordered: boolean; items: string[] } | null = null
  let code: { lang: string | null; lines: string[] } | null = null
  let quote: string[] | null = null

  const flushList = (key: string) => {
    if (!list) return
    const { ordered, items } = list
    const cls =
      'my-2 space-y-1 pl-5 text-ui leading-relaxed text-ink-2 marker:text-ink-3'
    out.push(
      ordered ? (
        <ol key={key} className={`${cls} list-decimal`}>
          {items.map((li, i) => (
            <li key={i} className="zrcin-break pl-0.5">
              {inlineMarkdown(li, onLink)}
            </li>
          ))}
        </ol>
      ) : (
        <ul key={key} className={`${cls} list-disc`}>
          {items.map((li, i) => (
            <li key={i} className="zrcin-break pl-0.5">
              {inlineMarkdown(li, onLink)}
            </li>
          ))}
        </ul>
      ),
    )
    list = null
  }

  const flushQuote = (key: string) => {
    if (!quote) return
    out.push(
      <blockquote
        key={key}
        className="my-2 border-l-2 border-hairline pl-3 text-ui leading-relaxed text-ink-2"
      >
        {quote.map((line, i) => (
          <p key={i} className="zrcin-break">
            {inlineMarkdown(line, onLink)}
          </p>
        ))}
      </blockquote>,
    )
    quote = null
  }

  const flushCode = (key: string) => {
    if (!code) return
    out.push(
      <div key={key} className="relative my-3">
        <pre
          className="zrcin-mono zrcin-break zrcin-inset overflow-x-auto overscroll-contain whitespace-pre-wrap rounded-lg p-3 text-caption leading-relaxed text-ink-2 [scrollbar-width:thin]"
        >
          {code.lines.join('\n')}
        </pre>
        {code.lang && (
          <span
            aria-hidden="true"
            className="pointer-events-none absolute right-2.5 top-1.5 select-none font-mono text-meta text-ink-3"
          >
            {code.lang}
          </span>
        )}
      </div>,
    )
    code = null
  }

  const flushAll = (idx: number) => {
    flushList(`l${idx}`)
    flushQuote(`q${idx}`)
  }

  for (let idx = 0; idx < src.length; idx++) {
    const raw = src[idx]
    const line = raw.trimEnd()

    if (line.startsWith('```')) {
      flushAll(idx)
      if (code) flushCode(`c${idx}`)
      else {
        const m = /^`{3,}\s*(\S+)\s*$/.exec(line)
        code = { lang: m?.[1] ?? null, lines: [] }
      }
      continue
    }
    if (code) {
      code.lines.push(raw)
      continue
    }

    // Block quote: `> …`, one paragraph per quoted line.
    const bq = /^>\s?(.*)$/.exec(line)
    if (bq) {
      flushList(`l${idx}`)
      if (!quote) quote = []
      quote.push(bq[1])
      continue
    }
    flushQuote(`q${idx}`)

    const h = /^(#{1,4})\s+(.*)$/.exec(line)
    if (h) {
      flushAll(idx)
      const level = h[1].length as 1 | 2 | 3 | 4
      const cls =
        level === 1
          ? 'mt-4 mb-2 text-h4 font-semibold leading-6 tracking-tight text-ink'
          : level === 2
            ? 'mt-4 mb-1.5 text-body font-semibold leading-5 text-ink'
            : 'mt-3 mb-1 text-ui font-semibold leading-5 text-ink-2'
      out.push(
        // A real heading role so a report can be navigated by heading in a
        // screen reader and by the browser's document outline; +1 keeps the
        // report's H1 below the console's page H1.
        <div key={`h${idx}`} className={cls} role="heading" aria-level={level + 1}>
          {inlineMarkdown(h[2], onLink)}
        </div>,
      )
      continue
    }

    const li = /^\s*[-*]\s+(.*)$/.exec(line)
    if (li) {
      if (!list || list.ordered) {
        flushList(`l${idx}`)
        list = { ordered: false, items: [] }
      }
      list.items.push(li[1])
      continue
    }

    const oli = /^\s*\d+[.)]\s+(.*)$/.exec(line)
    if (oli) {
      if (!list || !list.ordered) {
        flushList(`l${idx}`)
        list = { ordered: true, items: [] }
      }
      list.items.push(oli[1])
      continue
    }

    if (/^\s*(-{3,}|\*{3,}|_{3,})\s*$/.test(line)) {
      flushAll(idx)
      out.push(<hr key={`hr${idx}`} className="my-3 border-hairline" />)
      continue
    }

    // Pipe table: a header row followed by a delimiter row of the same width.
    // Cells keep the inline pass, and the whole table scrolls on its own
    // instead of widening the report column.
    const delimiter = tableCells(src[idx + 1] ?? '')
    if (line.includes('|') && delimiter.length > 0 && isTableDelimiter(delimiter)) {
      const header = tableCells(line)
      if (header.length === delimiter.length) {
        flushAll(idx)
        const rows: string[][] = []
        let end = idx + 2
        while (end < src.length && src[end].trim() !== '' && src[end].includes('|')) {
          rows.push(tableCells(src[end]))
          end += 1
        }
        out.push(
          <div key={`t${idx}`} className="my-3 overflow-x-auto overscroll-x-contain">
            <table className="w-full min-w-[26rem] border-collapse text-ui">
              <thead>
                <tr>
                  {header.map((cell, c) => (
                    <th
                      key={c}
                      scope="col"
                      className="border-b border-hairline px-2 py-1.5 text-left font-medium text-ink-2"
                    >
                      {inlineMarkdown(cell, onLink)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {rows.map((row, r) => (
                  <tr key={r} className="border-t border-hairline/60">
                    {header.map((_, c) => (
                      <td key={c} className="zrcin-break px-2 py-1.5 align-top text-ink-2">
                        {inlineMarkdown(row[c] ?? '', onLink)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>,
        )
        idx = end - 1
        continue
      }
    }

    if (line.trim() === '') {
      flushAll(idx)
      continue
    }

    flushAll(idx)
    out.push(
      <p key={`p${idx}`} className="zrcin-break my-2 text-ui leading-relaxed text-ink-2">
        {inlineMarkdown(line, onLink)}
      </p>,
    )
  }
  flushAll(src.length)
  flushCode('ctail')

  return <Fragment>{out}</Fragment>
}

/**
 * Inline pass shared by every text-bearing block (paragraph, heading, list
 * item, quote line). Only paired, non-empty markers become elements: `**x**`
 * a <strong>, `x` a <code>, `[label](href)` a link. A code span is literal —
 * markers inside it are never parsed. Lone or empty markers (`**`, `****`, an
 * unmatched backtick, ``) stay literal characters, so a half-written emphasis
 * never swallows the text after it.
 *
 * Links resolve by destination. An http(s) href is an anchor to a new tab; any
 * other safe href is only interactive when the host passed `onLink` (the report
 * preview routes `evidence/…` into its own preview sheet) — otherwise it stays
 * literal, since a bare relative href would navigate nowhere sane. A scheme
 * outside http(s) (`javascript:`, `data:`…) never becomes interactive.
 */
export function inlineMarkdown(text: string, onLink?: (href: string) => void): React.ReactNode[] {
  const out: React.ReactNode[] = []
  let textBuf = ''
  let key = 0
  const flushText = () => {
    if (textBuf) {
      out.push(textBuf)
      textBuf = ''
    }
  }
  let i = 0
  while (i < text.length) {
    if (text[i] === '`') {
      const end = text.indexOf('`', i + 1)
      if (end > i + 1) {
        flushText()
        out.push(
          <code key={key++} className="rounded bg-surface-2 px-1 font-mono text-caption">
            {text.slice(i + 1, end)}
          </code>,
        )
        i = end + 1
        continue
      }
    } else if (text.startsWith('**', i)) {
      const end = text.indexOf('**', i + 2)
      if (end > i + 2) {
        flushText()
        out.push(<strong key={key++} className="font-semibold">{text.slice(i + 2, end)}</strong>)
        i = end + 2
        continue
      }
    } else if (text[i] === '[') {
      const m = /^\[([^[\]]+)\]\(([^()\s]+)\)/.exec(text.slice(i))
      if (m) {
        const [, label, href] = m
        if (isSafeHref(href)) {
          if (/^https?:/i.test(href)) {
            flushText()
            out.push(
              <a
                key={key++}
                href={href}
                target="_blank"
                rel="noreferrer"
                className="zrcin-break rounded text-info underline underline-offset-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                {label}
              </a>,
            )
            i += m[0].length
            continue
          }
          if (onLink) {
            flushText()
            out.push(
              <button
                key={key++}
                type="button"
                onClick={() => onLink(href)}
                title={href}
                className="zrcin-break rounded text-info underline underline-offset-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                {label}
              </button>,
            )
            i += m[0].length
            continue
          }
        }
      }
    }
    textBuf += text[i]
    i++
  }
  flushText()
  return out
}

/** A link target the reader may follow: http(s), an in-page anchor, or a
 *  scheme-less relative path. `//host` is protocol-relative and reads as a
 *  foreign scheme, so it is excluded; anything with another scheme is not a
 *  navigation this console should perform. */
function isSafeHref(href: string): boolean {
  if (/^https?:\/\//i.test(href)) return true
  if (href.startsWith('#')) return true
  if (href.startsWith('//')) return false
  return !/^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(href)
}
