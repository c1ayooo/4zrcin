import type { HTTPFlowRecord, TrafficVerdict } from './types.ts'

/** Decode the native protobuf bytes field. Render text only; binary stays hex. */
export function bodyPreview(base64 = '', limit = 65536): {text: string; size: number; truncated: boolean; binary: boolean} {
  const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0))
  const prefix = bytes.subarray(0, limit)
  try {
    // Streaming permits a UTF-8 character to straddle the preview boundary.
    const text = new TextDecoder('utf-8', {fatal:true}).decode(prefix, {stream:bytes.length > limit})
    if (text.includes('\u0000')) throw new Error('binary')
    return {text, size:bytes.length, truncated:bytes.length > limit, binary:false}
  } catch {
    return {text:Array.from(prefix, b => b.toString(16).padStart(2, '0')).join(' '), size:bytes.length, truncated:bytes.length > limit, binary:true}
  }
}

export interface CapturePreviewFlags {
  /** The scan node never persisted the body bytes: what we show is a preview. */
  previewOnly: boolean
  /** The stored/forwarded body is shorter than the observed one. */
  truncated: boolean
  /** Either flag: the detail is not the exchange's original bytes. */
  partial: boolean
}

/**
 * The two body-completeness flags of one capture. The server derives them from
 * the harness's own Flow.Error prose and re-derives them on every read; a legacy
 * index row (whose JSON predates the fields) is reconciled from the preserved
 * error text here too, so an old capture is labelled honestly rather than shown
 * as complete.
 */
export function capturePreviewFlags(
  record: Pick<HTTPFlowRecord, 'preview_only' | 'truncated'> & { error?: string },
): CapturePreviewFlags {
  const error = (record.error ?? '').toLowerCase()
  const previewOnly = record.preview_only === true || error.includes('preview only')
  const truncated = record.truncated === true || error.includes('body truncated')
  return { previewOnly, truncated, partial: previewOnly || truncated }
}

/** One-line badge text for a partial capture ('' when the bytes are whole). */
export function capturePreviewBadge(flags: CapturePreviewFlags): string {
  if (flags.previewOnly && flags.truncated) return '仅预览 · 已截断'
  if (flags.previewOnly) return '仅预览'
  if (flags.truncated) return '已截断'
  return ''
}

/**
 * Operator copy for the detail pane: the difference between "the scan node kept
 * only a preview" and "the stored body was cut short" matters when a finding is
 * going to be cited, so both sentences say what is missing and what would make
 * it complete.
 */
export function capturePreviewNote(flags: CapturePreviewFlags): string {
  const notes: string[] = []
  if (flags.previewOnly) {
    notes.push(
      '仅预览：扫描节点没有保存这次交换的完整正文（traffic.body_storage 不是 disk）。默认只生成最多 4 KiB 的预览；在 cyber.yaml 开启 traffic.body_storage=disk 后才会保留完整正文。',
    )
  }
  if (flags.truncated) {
    notes.push(
      '已截断：保存的正文比实际观测到的短（受单条 8 MiB 上限或磁盘预算限制）。不要把这里的字节数当作完整响应长度；需要原文时请在宿主侧调整 traffic 限制后重放。',
    )
  }
  return notes.join(' ')
}

// A shadow judgment was recorded, never enforced: the badge names it "影子"
// and the muted variant keeps it visibly apart from a real block. Record rows
// get a quiet badge too — the judgment itself is the fact being shown.
export function verdictBadge(v: TrafficVerdict): {label: string; variant: 'danger' | 'warning' | 'muted'} | null {
  if (v.shadow) {
    const action = v.action === 'block' ? '拦截' : v.action === 'review' ? '转人工' : '放行'
    return {label: `影子·${action}`, variant: 'muted'}
  }
  switch (v.action) {
    case 'block':
      return {label: '拦截', variant: 'danger'}
    case 'review':
      return {label: '转人工', variant: 'warning'}
    case 'record':
      return {label: '放行', variant: 'muted'}
  }
  return null
}
