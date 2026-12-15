import { useEffect, useState } from 'react'
import { Clock, RefreshCw, TriangleAlert, Undo2, X } from 'lucide-react'
import { Badge, Button, Callout, Field, Input, SkeletonList, Spinner, useConfirm } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { usePoll } from '@/lib/hooks'
import type { RulePushNode, RuleSourceResponse, RuleSourceResult, RuleStatusResponse } from '@/lib/types'

/** The saved settings as the form edits them. The token starts empty because
 *  the server never echoes it; an empty save keeps the stored one. */
interface Form {
  repo: string
  token: string
  proxy: string
  interval: number
  clearToken: boolean
}

const EMPTY_FORM: Form = { repo: '', token: '', proxy: '', interval: 10, clearToken: false }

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
const PUSH_LABEL: Record<RulePushNode['content'], string> = { ok: '已到', failed: '失败', pending: '等待' }
const PUSH_BADGE: Record<RulePushNode['content'], 'success' | 'muted' | 'danger'> = {
  ok: 'success',
  failed: 'danger',
  pending: 'muted',
}

function shortCommit(commit?: string): string {
  return commit ? commit.slice(0, 8) : ''
}

/** The GitHub rule source: its settings on top, the last pass below. The
 *  server owns the pass; this panel starts one (the check is part of the same
 *  pass), cancels one, or rolls back to the previous successful commit. The
 *  token only ever shows whether one is stored. */
export function RuleSourcePanel() {
  const confirm = useConfirm()
  const source = usePoll(() => api.ruleSource(), 3000, [])
  const ruleStatus = usePoll(() => api.ruleStatus(), 3000, [])
  const push = (ruleStatus.data as RuleStatusResponse | undefined)?.push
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
      token: '',
      proxy: settings.proxy ?? '',
      interval: settings.interval_minutes,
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
    if (!Number.isInteger(form.interval) || form.interval < 0 || form.interval > 1440) {
      setError('保存失败：自动检查间隔必须是 0..1440 的整数分钟')
      return
    }
    setBusy(true)
    setError('')
    setNotice('')
    try {
      const res = await api.saveRuleSource({
        repo: form.repo.trim(),
        token: form.token.trim() || undefined,
        clear_token: form.clearToken || undefined,
        proxy: form.proxy.trim(),
        interval_minutes: form.interval,
      })
      const saved = res.settings
      setForm({
        repo: saved.repo,
        token: '',
        proxy: saved.proxy ?? '',
        interval: saved.interval_minutes,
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

        <div className="grid grid-cols-1 gap-2">
          <Field label="仓库" hint="owner/repo">
            <Input
              value={form.repo}
              onChange={e => change({ repo: e.target.value })}
              placeholder="c1ayooo/templates"
              className="font-mono text-caption"
              disabled={busy}
              aria-label="规则源仓库"
              autoComplete="off"
              spellCheck={false}
            />
          </Field>
        </div>

        <Field
          label="令牌"
          hint={form.clearToken
            ? '保存后清除已存令牌'
            : settings.token_set ? '已存令牌；留空保持不变' : '私有仓必填'}
        >
          <div className="flex items-center gap-2">
            <Input
              type="password"
              value={form.token}
              onChange={e => change({ token: e.target.value, clearToken: false })}
              placeholder={settings.token_set ? '已设置' : '可选'}
              className="font-mono text-caption"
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

        <Field label="同步代理" hint="留空跟随进程环境代理">
          <Input
            value={form.proxy}
            onChange={e => change({ proxy: e.target.value })}
            placeholder="http://127.0.0.1:7890"
            className="font-mono text-caption"
            disabled={busy}
            aria-label="规则源同步代理"
            autoComplete="off"
            spellCheck={false}
          />
        </Field>

        <Field label="自动检查间隔" hint="分钟；0 关闭自动检查">
          <Input
            type="number"
            min={0}
            max={1440}
            step={1}
            value={form.interval}
            onChange={e => {
              const next = Number(e.target.value)
              change({ interval: Number.isFinite(next) ? next : 0 })
            }}
            className="font-mono text-caption"
            disabled={busy}
            aria-label="规则源自动检查间隔"
          />
        </Field>

        <div className="flex justify-end">
          <Button
            size="sm"
            variant="outline"
            onClick={save}
            loading={busy}
            loadingLabel="保存"
            data-testid="rule-source-save"
          >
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
            <div className="flex flex-wrap items-center gap-2 text-caption text-ink-2" role="status" aria-busy="true">
              <Spinner size="sm" className="h-3.5 w-3.5" />
              <span className="min-w-0 zrcin-break">{`同步中：${status?.phase || '准备中'}`}</span>
              <Button size="xs" variant="outline" disabled={busy} onClick={cancel} data-testid="rule-source-cancel">
                <X className="h-3.5 w-3.5" />取消
              </Button>
            </div>
          )}
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-ink-2">
            <span className="inline-flex items-center gap-1">
              <Clock className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
              {state?.last_check_at ? `上次检查 ${fmtTime(state.last_check_at)}` : '尚未检查'}
            </span>
            {state?.commit && (
              <span className="font-mono text-meta text-ink-3">{`当前提交 ${shortCommit(state.commit)}`}</span>
            )}
          </div>
          {result ? (
            <div className="space-y-1.5">
              <div className="flex flex-wrap items-center gap-1.5 text-caption">
                <Badge size="sm" variant={RESULT_BADGE[result.status]}>{RESULT_LABEL[result.status]}</Badge>
                {(state?.consecutive_failures ?? 0) > 0 && (
                  <span className="text-meta text-ink-3">{`连续失败 ${state?.consecutive_failures} 次`}</span>
                )}
                <span className="zrcin-nums font-mono text-meta text-ink-3">
                  {`新增 ${result.added} · 更新 ${result.updated} · 删除 ${result.deleted} · 跳过 ${result.skipped}`}
                </span>
              </div>
              {result.note && <p className="zrcin-break text-caption leading-5 text-ink-2">{result.note}</p>}
              {result.status === 'failed' && result.error && (
                <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
                  <span className="zrcin-break">{`同步失败：${result.error}`}</span>
                </Callout>
              )}
              {result.audit_error && <p className="zrcin-break text-meta text-ink-3">{result.audit_error}</p>}
              {result.skipped_files && result.skipped_files.length > 0 && (
                <ul role="list" className="space-y-1" aria-label="同步跳过的文件">
                  {result.skipped_files.slice(0, 6).map(skip => (
                    <li key={skip.path} className="zrcin-break text-meta leading-4 text-ink-3">
                      <span className="font-mono text-ink-2">{skip.path}</span>：{skip.reason}
                    </li>
                  ))}
                  {result.skipped_files.length > 6 && (
                    <li className="text-meta text-ink-3">{`另有 ${result.skipped_files.length - 6} 条`}</li>
                  )}
                </ul>
              )}
            </div>
          ) : (
            <p className="text-caption leading-5 text-ink-3">尚未同步。</p>
          )}
          {push?.revision && (
            <div data-testid="rule-push" className="space-y-1 border-t border-hairline pt-2 text-caption text-ink-2">
              <div className="flex flex-wrap items-center gap-2">
                <span>节点下发</span>
                <span className="font-mono text-meta text-ink-3">{push.revision.slice(0, 8)}</span>
                {push.trigger_error ? (
                  <Badge size="sm" variant="danger">触发失败</Badge>
                ) : push.triggered_at && (
                  <span className="text-meta text-ink-3">{`上次触发 ${fmtTime(push.triggered_at)}`}</span>
                )}
              </div>
              {push.trigger_error && <p className="zrcin-break text-meta text-ink-3">{push.trigger_error}</p>}
              {(push.nodes ?? []).map((node: RulePushNode) => (
                <div key={node.id} className="flex flex-wrap items-center gap-1.5">
                  <span className="font-mono text-meta text-ink-2">{node.name || node.id}</span>
                  <Badge size="sm" variant={PUSH_BADGE[node.content]}>{`内容${PUSH_LABEL[node.content]}`}</Badge>
                  <Badge size="sm" variant={PUSH_BADGE[node.reload]}>{`重载${PUSH_LABEL[node.reload]}`}</Badge>
                  {node.error && <span className="zrcin-break text-meta text-ink-3">{node.error}</span>}
                </div>
              ))}
            </div>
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
