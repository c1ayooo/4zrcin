import { useEffect, useState } from 'react'
import { Clock, RefreshCw, TriangleAlert, Undo2, X } from 'lucide-react'
import { Badge, Button, Callout, Field, Input, SkeletonList, Spinner, useConfirm } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import type { RuleSourceResponse, RuleSourceResult } from '@/lib/types'

/** The saved settings as the form edits them. The token starts empty because
 *  the server never echoes it; an empty save keeps the stored one. */
interface Form {
  repo: string
  ref: string
  token: string
  proxy: string
  interval: number
  clearToken: boolean
}

const EMPTY_FORM: Form = { repo: '', ref: '', token: '', proxy: '', interval: 6, clearToken: false }

const RESULT_LABEL: Record<RuleSourceResult['status'], string> = {
  synced: '已同步',
  unchanged: '无变化',
  failed: '失败',
  canceled: '已取消',
}
const RESULT_BADGE: Record<RuleSourceResult['status'], 'success' | 'muted' | 'danger'> = {
  synced: 'success',
  unchanged: 'muted',
  failed: 'danger',
  canceled: 'muted',
}

function shortCommit(commit?: string): string {
  return commit ? commit.slice(0, 8) : ''
}

function fmtTime(raw?: string): string {
  if (!raw) return ''
  const at = new Date(raw)
  return Number.isNaN(at.getTime()) ? raw : at.toLocaleString()
}

/** The GitHub rule source: its settings on top, the last pass below. The
 *  server owns the pass; this panel starts one (the check is part of the same
 *  pass), cancels one, or rolls back to the previous successful commit. The
 *  token only ever shows whether one is stored. */
export function RuleSourcePanel() {
  const confirm = useConfirm()
  const source = usePoll(() => api.ruleSource(), 3000, [])
  const [form, setForm] = useState<Form>(EMPTY_FORM)
  const [seeded, setSeeded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const data: RuleSourceResponse | undefined = source.data
  const settings = data?.settings
  useEffect(() => {
    if (seeded || !settings) return
    setForm({
      repo: settings.repo,
      ref: settings.ref,
      token: '',
      proxy: settings.proxy ?? '',
      interval: settings.interval_hours,
      clearToken: false,
    })
    setSeeded(true)
  }, [settings, seeded])

  // No settings means the first read has not succeeded (or at all): never
  // render an editable empty form, because saving it would overwrite the
  // stored source with blanks.
  if (!settings) {
    return (
      <div data-testid="rule-source">
        <Panel title="规则源" bodyClassName="space-y-3">
          {source.error ? (
            <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
              <div className="flex flex-wrap items-center gap-2">
                <span className="min-w-0 zrcin-break">{`读取规则源失败：${source.error}`}</span>
                <Button size="xs" variant="outline" onClick={source.reload}>重试</Button>
              </div>
            </Callout>
          ) : (
            <div aria-busy="true"><SkeletonList count={3} /></div>
          )}
        </Panel>
      </div>
    )
  }

  const status = data?.status
  const state = status?.state
  const result = state?.last_result
  const running = Boolean(status?.running)
  const previous = state?.previous_commit ?? ''

  function change(patch: Partial<Form>) {
    setForm(current => ({ ...current, ...patch }))
  }

  async function act(action: () => Promise<unknown>, failure: string, done: string) {
    setBusy(true)
    setError('')
    setNotice('')
    try {
      await action()
      source.reload()
      setNotice(done)
    } catch (e) {
      setError(`${failure}：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  async function save() {
    if (!Number.isInteger(form.interval) || form.interval < 0 || form.interval > 168) {
      setError('保存失败：自动检查间隔必须是 0..168 的整数小时')
      return
    }
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const res = await api.saveRuleSource({
        repo: form.repo.trim(),
        ref: form.ref.trim(),
        token: form.token.trim() || undefined,
        clear_token: form.clearToken || undefined,
        proxy: form.proxy.trim(),
        interval_hours: form.interval,
      })
      const saved = res.settings
      setForm({
        repo: saved.repo,
        ref: saved.ref,
        token: '',
        proxy: saved.proxy ?? '',
        interval: saved.interval_hours,
        clearToken: false,
      })
      source.reload()
      setNotice('已保存。')
    } catch (e) {
      setError(`保存失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setBusy(false)
    }
  }

  async function sync() {
    await act(() => api.syncRuleSource(), '同步失败', '同步已开始。')
  }

  async function cancel() {
    await act(() => api.cancelRuleSource(), '取消失败', '已请求取消。')
  }

  async function rollback() {
    if (!previous) return
    if (!await confirm({
      title: '回退到上一次同步？',
      description: `规则库会整体换回提交 ${shortCommit(previous)} 的内容；手写规则不受影响。`,
      confirmLabel: '回退',
    })) return
    await act(() => api.rollbackRuleSource(), '回退失败', '回退已开始。')
  }

  return (
    <div data-testid="rule-source">
      <Panel title="规则源" bodyClassName="space-y-3">
        {source.error && (
          <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
            <div className="flex flex-wrap items-center gap-2">
              <span className="min-w-0 zrcin-break">{`读取规则源失败：${source.error}`}</span>
              <Button size="xs" variant="outline" onClick={source.reload}>重试</Button>
            </div>
          </Callout>
        )}
        {error && (
          <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
            <span className="zrcin-break">{error}</span>
          </Callout>
        )}
        {notice && (
          <Callout tone="success"><span className="zrcin-break">{notice}</span></Callout>
        )}

        <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
          <Field label="仓库" hint="owner/repo">
            <Input
              value={form.repo}
              onChange={e => change({ repo: e.target.value })}
              placeholder="c1ayooo/templates"
              className="font-mono text-[12px]"
              disabled={busy}
              aria-label="规则源仓库"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
          <Field label="分支或标签">
            <Input
              value={form.ref}
              onChange={e => change({ ref: e.target.value })}
              placeholder="4z/rules"
              className="font-mono text-[12px]"
              disabled={busy}
              aria-label="规则源分支或标签"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
        </div>

        <Field
          label="令牌"
          hint={form.clearToken
            ? '保存后清除已存令牌'
            : settings.token_set ? '已存令牌；留空保持不变' : '私有仓必填；只回显是否已设置'}
        >
          <div className="flex items-center gap-2">
            <Input
              type="password"
              value={form.token}
              onChange={e => change({ token: e.target.value, clearToken: false })}
              placeholder={settings.token_set ? '已设置' : '可选'}
              className="font-mono text-[12px]"
              disabled={busy}
              aria-label="规则源令牌"
              autoComplete="new-password"
            />
            {settings.token_set && (
              <Button
                size="xs"
                variant="ghost"
                disabled={busy}
                onClick={() => change({ clearToken: !form.clearToken, token: '' })}
                data-testid="rule-source-clear-token"
              >
                {form.clearToken ? '保留令牌' : '清除令牌'}
              </Button>
            )}
          </div>
        </Field>

        <Field label="同步代理" hint="可选；留空跟随进程环境代理">
          <Input
            value={form.proxy}
            onChange={e => change({ proxy: e.target.value })}
            placeholder="http://127.0.0.1:7890"
            className="font-mono text-[12px]"
            disabled={busy}
            aria-label="规则源同步代理"
            autoComplete="off"
            spellCheck={false}
          />
        </Field>

        <Field label="自动检查间隔" hint="小时；0 关闭自动检查。有更新时自动应用">
          <Input
            type="number"
            min={0}
            max={168}
            step={1}
            value={form.interval}
            onChange={e => {
              const next = Number(e.target.value)
              change({ interval: Number.isFinite(next) ? next : 0 })
            }}
            className="font-mono text-[12px]"
            disabled={busy}
            aria-label="规则源自动检查间隔"
          />
        </Field>

        <div className="flex justify-end">
          <Button
            size="sm"
            variant="outline"
            disabled={busy}
            onClick={save}
            aria-busy={busy}
            data-testid="rule-source-save"
          >
            {busy ? <Spinner size="sm" className="h-3.5 w-3.5" /> : null}
            保存
          </Button>
        </div>

        <div data-testid="rule-source-status" className="space-y-2 border-t border-hairline pt-3">
          {status?.state_error && (
            <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
              <span className="zrcin-break">{`同步清单不可用：${status.state_error}`}</span>
            </Callout>
          )}
          {running && (
            <div className="flex flex-wrap items-center gap-2 text-[12px] text-ink-2" role="status" aria-busy="true">
              <Spinner size="sm" className="h-3.5 w-3.5" />
              <span className="min-w-0 zrcin-break">{`同步中：${status?.phase || '准备中'}`}</span>
              <Button size="xs" variant="outline" disabled={busy} onClick={cancel} data-testid="rule-source-cancel">
                <X className="h-3.5 w-3.5" />取消
              </Button>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[12px] text-ink-2">
            <span className="inline-flex items-center gap-1">
              <Clock className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
              {state?.last_check_at ? `上次检查 ${fmtTime(state.last_check_at)}` : '尚未检查'}
            </span>
            {state?.commit && (
              <span className="font-mono text-[11px] text-ink-3">{`当前提交 ${shortCommit(state.commit)}`}</span>
            )}
          </div>
          {result ? (
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center gap-1.5 text-[12px]">
                <Badge size="sm" variant={RESULT_BADGE[result.status]}>{RESULT_LABEL[result.status]}</Badge>
                <span className="zrcin-nums font-mono text-[11px] text-ink-3">
                  {`新增 ${result.added} · 更新 ${result.updated} · 删除 ${result.deleted} · 跳过 ${result.skipped}`}
                </span>
              </div>
              {result.note && <p className="zrcin-break text-[12px] leading-5 text-ink-2">{result.note}</p>}
              {result.status === 'failed' && result.error && (
                <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                  <span className="zrcin-break">{`同步失败：${result.error}`}</span>
                </Callout>
              )}
              {result.audit_error && <p className="zrcin-break text-[11px] text-ink-3">{result.audit_error}</p>}
              {result.skipped_files && result.skipped_files.length > 0 && (
                <ul role="list" className="space-y-1" aria-label="同步跳过的文件">
                  {result.skipped_files.slice(0, 6).map(skip => (
                    <li key={skip.path} className="zrcin-break text-[11px] leading-4 text-ink-3">
                      <span className="font-mono text-ink-2">{skip.path}</span>：{skip.reason}
                    </li>
                  ))}
                  {result.skipped_files.length > 6 && (
                    <li className="text-[11px] text-ink-3">{`另有 ${result.skipped_files.length - 6} 条`}</li>
                  )}
                </ul>
              )}
            </div>
          ) : (
            <p className="text-[12px] leading-5 text-ink-3">尚未同步。</p>
          )}
          <div className="flex flex-wrap items-center justify-end gap-2">
            {previous && (
              <Button
                size="sm"
                variant="outline"
                disabled={busy || running}
                onClick={rollback}
                data-testid="rule-source-rollback"
              >
                <Undo2 className="h-3.5 w-3.5" />回退到上一次
              </Button>
            )}
            <Button
              size="sm"
              disabled={busy || running}
              onClick={sync}
              data-testid="rule-source-sync"
              aria-busy={busy}
            >
              <RefreshCw className="h-3.5 w-3.5" />立即同步
            </Button>
          </div>
        </div>
      </Panel>
    </div>
  )
}
