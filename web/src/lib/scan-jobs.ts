// 扫描作业的纯函数投影：状态到文案/语义色的映射与「是否仍在进行」。
// 语义与后端一致（internal/model/scanjob.go）：submitting/rejected 是本项目
// 自己的状态，其余沿用 Hub 的 cyber.scan.ScanStatus 名字。

import type { ScanJob, ScanJobStatus } from './types.ts'

export const SCAN_JOB_STATUSES: readonly ScanJobStatus[] = [
  'submitting',
  'rejected',
  'queued',
  'running',
  'completed',
  'failed',
  'canceled',
]

/** 状态 → 展示文案。提交中不是「排队」：答案还没回来。 */
export function scanJobStatusLabel(status: ScanJobStatus): string {
  switch (status) {
    case 'submitting':
      return '提交中'
    case 'rejected':
      return '已拒绝'
    case 'queued':
      return '排队中'
    case 'running':
      return '进行中'
    case 'completed':
      return '已完成'
    case 'failed':
      return '失败'
    case 'canceled':
      return '已取消'
  }
}

/** 状态 → StatusIndicator 的语义。拒绝按错误显示：原因就写在行上。 */
export function scanJobStatusKind(status: ScanJobStatus): 'idle' | 'running' | 'pending' | 'success' | 'error' | 'warning' {
  switch (status) {
    case 'submitting':
    case 'queued':
      return 'pending'
    case 'running':
      return 'running'
    case 'completed':
      return 'success'
    case 'rejected':
    case 'failed':
      return 'error'
    case 'canceled':
      return 'idle'
  }
}

/** 还可能变化的作业：这些行在的时候页面定时刷新。 */
export function scanJobLive(status: ScanJobStatus): boolean {
  return status === 'submitting' || status === 'queued' || status === 'running'
}

/** 是否有可取消的作业：只有 Hub 接受过（有 scan_id）的行才取消得到。 */
export function scanJobCancelable(job: ScanJob): boolean {
  return Boolean(job.scan_id) && (job.status === 'queued' || job.status === 'running')
}

/** 提交选项的一行摘要，如 quick · 验证关 · 狙击。 */
export function scanJobOptionsLabel(job: Pick<ScanJob, 'mode' | 'verify' | 'sniper'>): string {
  const parts = [job.mode]
  if (job.verify === true) parts.push('验证开')
  if (job.verify === false) parts.push('验证关')
  if (job.sniper) parts.push('狙击')
  return parts.join(' · ')
}

/** 一个产物的单行摘要。 */
export function scanArtifactLabel(a: { tool: string; kind: string; target: string }): string {
  return `${a.tool}/${a.kind} · ${a.target}`
}
