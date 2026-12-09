import { useEffect, useRef, useState } from 'react'
import { Badge, Button, Callout, Checkbox, Field, Input } from '@cyber/ui'
import { Panel } from './Page'
import { api } from '@/lib/api'
import { runWindowDraft, runWindowIsEmpty, runWindowPatch, type RunWindowDraft } from '@/lib/run-window'
import type { ProjectInfo } from '@/lib/types'

/**
 * 每日运行窗口（4zcontrol/runwindow）：启用开关、启动与暂停时间、IANA 时区。
 * 写入走项目设置的 PUT；保存失败服务端给字段级原因（400），原配置不动。
 * 全空等于「没有窗口」，保存发送 null 清掉配置。
 */
export function RunWindowPanel({ project, onSaved, onDirty }: {
  project: ProjectInfo
  onSaved: () => void
  onDirty: (id: string, dirty: boolean) => void
}) {
  const baseline = useRef(runWindowDraft(project))
  const [draft, setDraft] = useState(baseline.current)
  const [busy, setBusy] = useState(false)
  const lock = useRef(false)
  const [error, setError] = useState('')
  const [note, setNote] = useState('')
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline.current)

  useEffect(() => {
    const incoming = runWindowDraft(project)
    const previous = baseline.current
    baseline.current = incoming
    setDraft(current => {
      const untouched = JSON.stringify(current) === JSON.stringify(previous)
      return untouched ? incoming : current
    })
  }, [project])
  useEffect(() => { onDirty(project.id, dirty) }, [project.id, dirty, onDirty])
  useEffect(() => () => onDirty(project.id, false), [project.id, onDirty])

  async function save() {
    if (lock.current) return
    lock.current = true
    setBusy(true); setError(''); setNote('')
    try {
      const patch = runWindowPatch(baseline.current, draft)
      if (!('run_window' in patch)) return
      const saved = await api.updateProject(project.id, patch as Parameters<typeof api.updateProject>[1])
      baseline.current = runWindowDraft(saved)
      setDraft(baseline.current)
      setNote(runWindowIsEmpty(baseline.current) ? '已清除运行窗口配置。' : '已保存。到暂停时间项目自动暂停，到启动时间自动恢复。')
      onSaved()
    } catch (e) { setError(e instanceof Error ? e.message : String(e)) }
    finally { lock.current = false; setBusy(false) }
  }

  return <Panel
    title="运行窗口"
    extra={dirty ? <Badge variant="warning" size="sm">未保存</Badge> : undefined}
    bodyClassName="@container space-y-4"
  >
    <fieldset disabled={busy} className="min-w-0 space-y-4">
      <label className="flex items-center gap-2 text-ui text-ink-1">
        <Checkbox
          aria-label={`${project.name} 启用运行窗口`}
          checked={draft.enabled}
          onCheckedChange={checked => setDraft(current => ({ ...current, enabled: checked === true }))}
        />
        启用运行窗口
      </label>
      <div className="grid min-w-0 gap-4 @md:grid-cols-3">
        <Field label="启动时间" hint="每日 HH:MM">
          <Input aria-label={`${project.name} 的启动时间`} spellCheck={false} placeholder="08:00" value={draft.start_time}
            onChange={e => setDraft(current => ({ ...current, start_time: e.target.value }))} />
        </Field>
        <Field label="暂停时间" hint="每日 HH:MM；晚于启动时间时窗口跨午夜">
          <Input aria-label={`${project.name} 的暂停时间`} spellCheck={false} placeholder="22:00" value={draft.pause_time}
            onChange={e => setDraft(current => ({ ...current, pause_time: e.target.value }))} />
        </Field>
        <Field label="时区" hint="IANA 名称">
          <Input aria-label={`${project.name} 的运行窗口时区`} spellCheck={false} autoCapitalize="none" placeholder="Asia/Shanghai" value={draft.time_zone}
            onChange={e => setDraft(current => ({ ...current, time_zone: e.target.value }))} />
        </Field>
      </div>
      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-4">
        <Button size="sm" variant="soft" onClick={() => void save()} disabled={!dirty} loading={busy} loadingLabel="保存中…">
          保存运行窗口
        </Button>
        <Button size="sm" variant="ghost" disabled={busy || !dirty} onClick={() => { setDraft(baseline.current); setError(''); setNote('') }}>撤销改动</Button>
      </div>
    </fieldset>
    <div aria-live="polite" className="space-y-2">
      {note && <Callout tone="success">{note}</Callout>}
      {error && <Callout tone="destructive">保存失败：{error}</Callout>}
    </div>
  </Panel>
}
