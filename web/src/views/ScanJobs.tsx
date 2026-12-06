// 扫描作业（执行环境 → 扫描作业，upstream-backlog 11）：操作员直接对 Hub
// 下发扫描，本项目自己的账本行是列表的全部来源；Hub 的实时状态由服务端合并。
// 提交是操作员动作：拒绝的原因（比如 Hub 上没有扫描节点）原样显示，不留下
// 「进行中」的假状态。

import { useEffect, useMemo, useRef, useState } from 'react'
import { Radar, RefreshCw, Satellite, SearchCheck } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  Spinner,
  StatusIndicator,
  Switch,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtInt, fmtTime } from '@/lib/format'
import { useLoad, usePoll } from '@/lib/hooks'
import {
  scanArtifactLabel,
  scanJobCancelable,
  scanJobLive,
  scanJobOptionsLabel,
  scanJobStatusKind,
  scanJobStatusLabel,
} from '@/lib/scan-jobs.ts'
import type { ScanJob } from '@/lib/types.ts'

const MODES = [
  { id: 'quick', label: 'quick（发现 + Web 探测 + 指纹 POC）' },
  { id: 'full', label: 'full（在 quick 之上加全端口与深度爬取）' },
] as const

type VerifyChoice = 'default' | 'on' | 'off'

const VERIFY_CHOICES: { id: VerifyChoice; label: string }[] = [
  { id: 'default', label: '节点默认' },
  { id: 'on', label: '开启（AI 验证发现）' },
  { id: 'off', label: '关闭' },
]

/** 提交表单。目标与模式必填；AI 验证是三态（不选 = 由执行节点决定）。 */
function SubmitForm({ onSubmitted }: { onSubmitted: (job: ScanJob) => void }) {
  const [target, setTarget] = useState('')
  const [mode, setMode] = useState<'quick' | 'full'>('quick')
  const [verify, setVerify] = useState<VerifyChoice>('default')
  const [sniper, setSniper] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const submitting = useRef(false)
  const invalid = target.trim() === ''

  async function submit() {
    if (submitting.current || invalid) return
    submitting.current = true
    setBusy(true)
    setError('')
    try {
      const { job } = await api.createScan({
        target: target.trim(),
        mode,
        verify: verify === 'default' ? undefined : verify === 'on',
        sniper,
      })
      setTarget('')
      setSniper(false)
      setVerify('default')
      onSubmitted(job)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      submitting.current = false
      setBusy(false)
    }
  }

  return (
    <Panel title="提交扫描">
      <form
        className="grid gap-3 sm:grid-cols-2"
        aria-busy={busy}
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        <div className="sm:col-span-2">
          <Field label="目标（必填）" hint="单个目标：IP、host、IP:port 或 http(s) 地址；网段由 Hub 拒绝。">
            <Input
              value={target}
              onChange={(e) => setTarget(e.target.value)}
              placeholder="例如 10.0.0.5 或 http://lab.example:8080"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
        </div>
        <Field label="模式">
          <Select value={mode} onValueChange={(v) => setMode(v as 'quick' | 'full')}>
            <SelectTrigger aria-label="扫描模式">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {MODES.map((m) => (
                <SelectItem key={m.id} value={m.id}>
                  {m.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field label="AI 验证">
          <Select value={verify} onValueChange={(v) => setVerify(v as VerifyChoice)}>
            <SelectTrigger aria-label="AI 验证">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {VERIFY_CHOICES.map((c) => (
                <SelectItem key={c.id} value={c.id}>
                  {c.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <label className="flex items-center gap-2.5 text-ui text-ink-2 sm:col-span-2">
          <Switch checked={sniper} onCheckedChange={setSniper} aria-label="狙击：研究指纹相关的公开漏洞" />
          狙击（研究指纹相关的公开漏洞，不当成漏洞确认）
        </label>
        {error && (
          <div className="sm:col-span-2">
            <Callout tone="destructive">{error}</Callout>
          </div>
        )}
        <div className="sm:col-span-2">
          <Button type="submit" disabled={busy || invalid}>
            {busy && <Spinner className="h-3.5 w-3.5" />}
            提交扫描
          </Button>
        </div>
      </form>
    </Panel>
  )
}

/** 产物弹窗：拉回的记录列表 + 拉取 + 导入为资产。 */
function ArtifactsDialog({ job, onClose }: { job: ScanJob; onClose: () => void }) {
  const [pulling, setPulling] = useState(false)
  const [importing, setImporting] = useState(false)
  const [error, setError] = useState('')
  const [imported, setImported] = useState('')
  const loaded = useLoad(() => api.scanArtifacts(job.id), [job.id])
  const artifacts = loaded.data?.artifacts ?? []
  const hasGogo = artifacts.some((a) => a.tool === 'gogo' && a.kind === 'service')

  async function pull() {
    setPulling(true)
    setError('')
    try {
      await api.pullScanArtifacts(job.id)
      loaded.reload()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setPulling(false)
    }
  }

  async function importAssets() {
    setImporting(true)
    setError('')
    setImported('')
    try {
      const res = await api.importScanAssets(job.id)
      setImported(`已导入 ${fmtInt(res.records)} 条记录（${fmtInt(res.hosts)} 个主机），生成 ${fmtInt(res.facts)} 条事实，证据 ${res.evidence_id}`)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setImporting(false)
    }
  }

  return (
    <Dialog open onOpenChange={(next) => { if (!pulling && !importing) onClose() }}>
      <DialogContent className="max-h-[90dvh] max-w-2xl overflow-y-auto overscroll-contain" aria-busy={pulling || importing}>
        <DialogHeader>
          <DialogTitle>扫描产物 · {job.target}</DialogTitle>
          <DialogDescription>原始产物按游标从 Hub 归档拉回，落在案例目录 .scans/{job.id}.jsonl。</DialogDescription>
        </DialogHeader>
        {error && <Callout tone="destructive">{error}</Callout>}
        {imported && <Callout tone="success">{imported}</Callout>}
        {loaded.loading ? (
          <SkeletonList count={3} />
        ) : artifacts.length === 0 ? (
          <EmptyState
            icon={Satellite}
            title="还没有拉回产物"
            description="作业有产出后，点「拉取产物」从 Hub 归档取回。"
          />
        ) : (
          <div className="divide-y divide-hairline" role="list" aria-label="扫描产物">
            {artifacts.map((a) => (
              <div key={a.result_id} role="listitem" className="min-w-0 py-2.5 first:pt-0 last:pb-0">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <span className="zrcin-break font-mono text-[12px] text-ink">{a.tool}/{a.kind}</span>
                  <span className="zrcin-break min-w-0 flex-1 font-mono text-[12px] text-ink-2">{a.target}</span>
                  {a.loot?.verification_status && (
                    <Badge size="sm" variant={a.loot.verification_status === 'confirmed' ? 'success' : 'muted'}>
                      {a.loot.verification_status}
                    </Badge>
                  )}
                  {a.loot?.priority && <Badge size="sm" variant="secondary">{a.loot.priority}</Badge>}
                </div>
                {a.loot?.description && <p className="zrcin-break mt-1 text-caption text-ink-3">{a.loot.description}</p>}
                <p className="zrcin-nums mt-0.5 font-mono text-[11px] text-ink-3">{fmtInt(a.size)} 字节 · {fmtTime(a.emitted_at)}</p>
              </div>
            ))}
          </div>
        )}
        <DialogFooter>
          <Button size="sm" variant="outline" disabled={pulling} onClick={() => void pull()}>
            {pulling && <Spinner className="h-3.5 w-3.5" />}
            拉取产物
          </Button>
          <Button size="sm" disabled={importing || !hasGogo || artifacts.length === 0} onClick={() => void importAssets()}>
            {importing && <Spinner className="h-3.5 w-3.5" />}
            导入为资产
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/**
 * 扫描作业页：提交、列表（合并 Hub 实时状态）、取消、产物。有进行中的作业时
 * 定时刷新，其余时候列表是账本的静态投影。
 */
export function ScanJobs() {
  const [pollMs, setPollMs] = useState(0)
  const jobs = usePoll(api.scans, pollMs)
  const rows = jobs.data?.scans ?? []
  const hasLive = rows.some((job) => scanJobLive(job.status))
  // 有进行中的作业才开 5 秒轮询；从静止进入进行中时立即刷一次。
  useEffect(() => {
    setPollMs(hasLive ? 5000 : 0)
  }, [hasLive])
  const [success, setSuccess] = useState('')
  const [actionError, setActionError] = useState('')
  const [openJob, setOpenJob] = useState<ScanJob | null>(null)
  const confirm = useConfirm()
  const liveCount = useMemo(() => rows.filter((j) => scanJobLive(j.status)).length, [rows])

  async function cancel(job: ScanJob) {
    const ok = await confirm({
      destructive: true,
      title: '取消这个扫描作业？',
      description: `对 ${job.target} 的${scanJobOptionsLabel(job)}扫描会被停止，已收集的产物保留在 Hub 归档。`,
      confirmLabel: '取消作业',
    })
    if (!ok) return
    setActionError('')
    try {
      await api.cancelScan(job.id)
      jobs.reload()
    } catch (e) {
      setActionError(e instanceof Error ? e.message : String(e))
    }
  }

  return (
    <Page
      title="扫描作业"
      subtitle="把扫描直接交给 Hub 执行，不经模型调度；列表只包含本项目提交的作业"
      actions={
        <Button size="sm" variant="outline" disabled={jobs.refreshing} aria-label="刷新扫描作业" onClick={() => jobs.reload()}>
          <RefreshCw className={jobs.refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} />
          刷新
        </Button>
      }
    >
      <div className="mx-auto max-w-[1200px] space-y-4 pb-6">
        {jobs.error && (
          <Callout tone="destructive">
            {jobs.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={() => jobs.reload()}>重试</Button>
          </Callout>
        )}
        {jobs.data?.hub_error && (
          <Callout tone="warning">Hub 此刻读不到，以下为账本记录的状态：{jobs.data.hub_error}</Callout>
        )}
        {success && <Callout tone="success">{success}</Callout>}
        {actionError && <Callout tone="destructive">{actionError}</Callout>}

        <SubmitForm
          onSubmitted={(job) => {
            setActionError('')
            setSuccess(`已提交对 ${job.target} 的${scanJobOptionsLabel(job)}扫描（${scanJobStatusLabel(job.status)}）。`)
            jobs.reload()
          }}
        />

        <Panel title={`作业列表${rows.length > 0 ? ` · ${rows.length} 条` : ''}`}
          extra={liveCount > 0 ? <StatusIndicator status="running" label={`${liveCount} 个进行中`} /> : undefined}>
          {jobs.loading ? (
            <SkeletonList count={3} />
          ) : rows.length === 0 ? (
            <EmptyState
              icon={Radar}
              title="还没有提交过扫描作业"
              description="填好目标后点「提交扫描」；Hub 上没有扫描节点时提交会被拒绝，原因会记在这一页。"
            />
          ) : (
            <div className="divide-y divide-hairline">
              {rows.map((job) => (
                <div key={job.id} className="zrcin-hover-row min-w-0 py-3 first:pt-0 last:pb-0">
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
                    <StatusIndicator status={scanJobStatusKind(job.status)} label={scanJobStatusLabel(job.status)} />
                    <span className="zrcin-break font-mono text-[13px] font-medium text-ink">{job.target}</span>
                    <span className="font-mono text-[11px] text-ink-3">{scanJobOptionsLabel(job)}</span>
                    <span className="zrcin-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
                      {fmtTime(job.submitted_at)}
                    </span>
                  </div>
                  {(job.progress || job.error) && (
                    <p className={`zrcin-break mt-1 text-caption ${job.error ? 'text-destructive' : 'text-ink-3'}`}>
                      {job.error || job.progress}
                    </p>
                  )}
                  <div className="mt-1.5 flex flex-wrap items-center gap-1">
                    {scanJobCancelable(job) && (
                      <Button size="xs" variant="ghost" onClick={() => void cancel(job)}>取消作业</Button>
                    )}
                    {job.scan_id && (
                      <Button
                        size="xs"
                        variant="ghost"
                        onClick={() => { setSuccess(''); setActionError(''); setOpenJob(job) }}
                      >
                        <SearchCheck className="h-3.5 w-3.5" aria-hidden="true" />
                        查看产物
                      </Button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </Panel>
      </div>
      {openJob && <ArtifactsDialog job={openJob} onClose={() => setOpenJob(null)} />}
    </Page>
  )
}
