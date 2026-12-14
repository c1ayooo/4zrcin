// 每日运行窗口（4zcontrol/runwindow）：项目每天允许对外执行的时段。读取与保存
// 走项目面的 /api/run-window——保存先在服务端整体校验，被拒时 400 带出错字段的
// 原因、原配置不动；全空等于「没有窗口」，保存发送 null 清掉配置，窗口自己的
// 暂停当场释放。窗口关闭时页头出「窗口外」徽标，这里不重复状态。
import { useEffect, useState } from 'react'
import { Pencil, Save, X } from 'lucide-react'
import { Badge, Button, Callout, Field, Input, SkeletonCard, Switch } from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import type { AsyncState } from '@/lib/hooks'
import { runWindowConfig, runWindowDirty, runWindowDraft, type RunWindowDraft } from '@/lib/run-window'
import { saveErrorMessage } from '@/lib/scope-fence'
import type { RunWindowConfig, RunWindowSettings } from '@/lib/types'

export function RunWindowPanel({ settings, onSaved, onDirtyChange }: {
  settings: AsyncState<RunWindowSettings>
  onSaved?: () => void
  onDirtyChange?: (dirty: boolean) => void
}) {
  const view = settings.data
  const [editing, setEditing] = useState(false)

  return (
    <Panel
      data-testid="run-window-card"
      title="运行窗口"
      extra={
        view && !editing ? (
          <Button size="xs" variant="outline" onClick={() => setEditing(true)}>
            <Pencil className="h-3.5 w-3.5" /> 编辑
          </Button>
        ) : undefined
      }
      bodyClassName="@container space-y-3"
    >
      {settings.loading && !settings.data ? (
        <SkeletonCard />
      ) : settings.error ? (
        <Callout tone="destructive">运行窗口没读到：{settings.error}</Callout>
      ) : view && editing ? (
        <RunWindowEditor
          base={view.run_window}
          onDirty={onDirtyChange}
          // 保存的响应就是新的配置：先写回，再关编辑态。事件回调之外的状态更新
          // 是同步刷新的，顺序反了会先按旧配置渲染一次只读态。
          onDone={(saved) => { settings.setData(saved); setEditing(false); onSaved?.() }}
          onCancel={() => setEditing(false)}
        />
      ) : view ? (
        <RunWindowReadonly cfg={view.run_window} />
      ) : null}
    </Panel>
  )
}

function RunWindowReadonly({ cfg }: { cfg: RunWindowConfig | null }) {
  return (
    <div className="space-y-2" data-testid="run-window-readonly">
      {cfg ? (
        <Badge size="sm" variant={cfg.enabled ? 'success' : 'muted'}>{cfg.enabled ? '已启用' : '已停用'}</Badge>
      ) : (
        <Badge size="sm" variant="outline">未配置</Badge>
      )}
      {cfg ? (
        <p className="zrcin-mono zrcin-break text-ui text-ink-2">每日 {cfg.start_time}–{cfg.pause_time} · {cfg.time_zone}</p>
      ) : (
        <p className="text-caption text-ink-3">未配置：项目不受时段限制。</p>
      )}
    </div>
  )
}

function RunWindowEditor({ base, onDone, onCancel, onDirty }: {
  base: RunWindowConfig | null
  onDone: (saved: RunWindowSettings) => void
  onCancel: () => void
  onDirty?: (dirty: boolean) => void
}) {
  const [draft, setDraft] = useState(() => runWindowDraft(base))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const dirty = runWindowDirty(base, draft)
  const patch = (change: Partial<RunWindowDraft>) => setDraft((current) => ({ ...current, ...change }))

  useEffect(() => {
    onDirty?.(dirty)
    return () => onDirty?.(false)
  }, [dirty, onDirty])

  async function save() {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      onDone(await api.saveRunWindow(runWindowConfig(draft)))
    } catch (e) {
      setError(saveErrorMessage(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3" data-testid="run-window-editor">
      <label className="flex items-center gap-2 text-ui text-ink-2">
        <Switch checked={draft.enabled} onCheckedChange={(on) => patch({ enabled: on })} aria-label="启用运行窗口" />
        启用
      </label>
      <div className="grid min-w-0 gap-3 @md:grid-cols-2">
        <Field label="启动时间" hint="每日 HH:MM">
          <Input
            aria-label="运行窗口启动时间"
            spellCheck={false}
            placeholder="08:00"
            value={draft.start_time}
            onChange={(e) => patch({ start_time: e.target.value })}
          />
        </Field>
        <Field label="暂停时间" hint="每日 HH:MM；早于启动时间则跨午夜">
          <Input
            aria-label="运行窗口暂停时间"
            spellCheck={false}
            placeholder="22:00"
            value={draft.pause_time}
            onChange={(e) => patch({ pause_time: e.target.value })}
          />
        </Field>
        <Field label="时区" hint="IANA 名称" className="@md:col-span-2">
          <Input
            aria-label="运行窗口时区"
            spellCheck={false}
            autoCapitalize="none"
            placeholder="Asia/Shanghai"
            value={draft.time_zone}
            onChange={(e) => patch({ time_zone: e.target.value })}
          />
        </Field>
      </div>
      {error && <Callout tone="destructive">{error}</Callout>}
      <div className="flex flex-wrap items-center gap-2">
        <Button size="xs" onClick={() => void save()} disabled={busy || !dirty}>
          <Save className="h-3.5 w-3.5" /> {busy ? '保存中…' : '保存'}
        </Button>
        <Button size="xs" variant="ghost" onClick={onCancel} disabled={busy}>
          <X className="h-3.5 w-3.5" /> 取消
        </Button>
      </div>
    </div>
  )
}
