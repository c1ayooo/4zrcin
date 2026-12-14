/**
 * JSON evidence is common on the write side: an API response body, a cloud
 * metadata document, a Terraform state pulled from an object store. Stored as
 * one line it is unreadable, and many of these documents nest another JSON
 * document inside a string field (`{"body":"{\n  \"version\": 4 ...}"}`).
 *
 * This module is a display transform only: the object is re-serialised with
 * indentation for reading, and a top-level string that is itself a JSON object
 * is offered as an extra block. The stored bytes are never rewritten and the
 * caller keeps the original text when parsing fails.
 */

export interface JSONEvidence {
  /** The document, re-indented. A trailing `HTTP:<code>` line is kept as-is. */
  text: string
  /** Top-level string fields that hold a JSON document, decoded for reading. */
  nested: Array<{ key: string; text: string }>
}

/**
 * Executors append the submit result to a response body as one `HTTP:<code>`
 * line; it is part of the observation, so it stays after the document.
 */
const TRAILING_STATUS = /\n\s*HTTP:(\d{3})\s*$/

function parseJSONObject(text: string): unknown {
  const trimmed = text.trim()
  if (trimmed === '') return undefined
  const head = trimmed[0]
  if (head !== '{' && head !== '[') return undefined
  try {
    const value: unknown = JSON.parse(trimmed)
    return value && typeof value === 'object' ? value : undefined
  } catch {
    return undefined
  }
}

export function parseJSONEvidence(raw: string): JSONEvidence | null {
  if (!raw || typeof raw !== 'string') return null
  const trimmed = raw.trim()
  if (trimmed === '') return null
  const status = TRAILING_STATUS.exec(trimmed)
  const doc = status ? trimmed.slice(0, status.index) : trimmed
  const value = parseJSONObject(doc)
  if (value === undefined) return null

  const nested: Array<{ key: string; text: string }> = []
  if (!Array.isArray(value)) {
    for (const [key, field] of Object.entries(value as Record<string, unknown>)) {
      if (typeof field !== 'string') continue
      const inner = parseJSONObject(field)
      if (inner === undefined) continue
      nested.push({ key, text: JSON.stringify(inner, null, 2) })
    }
  }

  const suffix = status ? `\n\nHTTP:${status[1]}` : ''
  return { text: JSON.stringify(value, null, 2) + suffix, nested }
}
