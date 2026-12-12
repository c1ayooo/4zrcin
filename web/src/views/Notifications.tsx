import { useEffect, useMemo, useState } from 'react'
import { Bell, Plus, RefreshCw, Send, Trash2 } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  Dialog,
  DialogContent,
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
  Switch,
  Textarea,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { ImConfigPanel } from '@/components/ImConfigPanel'
import { api } from '@/lib/api'
import type { CollabPlatform } from '@/lib/app-catalog'
import {
  CHANNEL_FIELDS,
  SEVERITY_OPTIONS,
  buildChannelConfig,
  formatRecipients,
  type ChannelFieldDef,
} from '@/lib/notify-fields'
import { useLoad } from '@/lib/hooks'
import type { NotifyChannel, NotifyDelivery } from '@/lib/types'

/** 编辑器里的通道草稿。config 的值保持字符串形态（掩码值原样保留），
 *  在保存前按通道字段表做形状转换（收件人数组、布尔 TLS、请求头映射）。 */
interface Draft {
  id?: string
  name: string
  kind: string
  enabled: boolean
  mode: 'realtime' | 'digest'
  rate_per_min: number
  events: string[]
  /** 通知内容类型下的细分勾选；空数组=该类型全部带上。 */
  details: string[]
  min_severity: string
  config: Record<string, string>
}

const STATE_BADGE: Record<NotifyDelivery['state'], { label: string; variant: 'success' | 'warning' | 'destructive' }> = {
  sent: { label: '已送达', variant: 'success' },
  pending: { label: '待发送', variant: 'warning' },
  failed: { label: '失败', variant: 'destructive' },
}

function emptyDraft(kind: string): Draft {
  return { name: '', kind, enabled: true, mode: 'realtime', rate_per_min: 0, events: [], details: [], min_severity: '', config: {} }
}

export function Notifications({ focus = null }: { focus?: CollabPlatform | null } = {}) {
  const meta = useLoad(() => api.notifyMeta(), [])
  const channels = useLoad(() => api.notifyChannels(), [])
  const deliveries = useLoad(() => api.notifyDeliveries(), [])
  const confirm = useConfirm()

  // 全局设置跟随 meta 一次初始化，之后本地编辑、显式保存。
  const [settings, setSettings] = useState<{ enabled: boolean; base_url: string; digest_minutes: number } | null>(null)
  useEffect(() => {
    if (meta.data && settings === null) {
      setSettings({ enabled: meta.data.enabled, base_url: meta.data.base_url ?? '', digest_minutes: meta.data.digest_minutes })
    }
  }, [meta.data, settings])

  const [draft, setDraft] = useState<Draft | null>(null)
  const [busy, setBusy] = useState(false)
  // Receipts carry the panel they belong to: a 测试/删除/启停 result rendered at
  // the page top was off-screen whenever the channel list had scrolled (2026-11-29 review).
  const [note, setNote] = useState<{ tone: 'success' | 'destructive'; text: string; scope: 'settings' | 'channels' | 'deliveries' } | null>(null)

  const eventKinds = meta.data?.event_kinds ?? []
  const channelKinds = meta.data?.channel_kinds ?? []
  const kindLabel = (id: string) => channelKinds.find((k) => k.id === id)?.label ?? id

  function openCreate() {
    setDraft(emptyDraft(channelKinds[0]?.id ?? 'dingtalk'))
  }
  function openEdit(ch: NotifyChannel) {
    const config: Record<string, string> = {}
    for (const [k, v] of Object.entries(ch.config ?? {})) {
      config[k] = Array.isArray(v) ? formatRecipients(v) : String(v ?? '')
    }
    setDraft({
      id: ch.id,
      name: ch.name,
      kind: ch.kind,
      enabled: ch.enabled,
      mode: ch.mode,
      rate_per_min: ch.rate_per_min,
      events: ch.events ?? [],
      details: ch.details ?? [],
      min_severity: ch.min_severity ?? '',
      config,
    })
  }

  async function saveDraft() {
    if (!draft) return
    if (!draft.name.trim()) {
      setNote({ tone: 'destructive', text: '通道名称不能为空', scope: 'channels' })
      return
    }
    setBusy(true)
    setNote(null)
    try {
      const config = buildChannelConfig(draft.kind, draft.config)
      // 未勾选「GitHub 情报」时不带细分项，避免停用该类型后残留上次的选择。
      const body = { ...draft, details: draft.events.includes('github_finding') ? draft.details : [], config }
      if (draft.id) {
        await api.notifyUpdateChannel(draft.id, body)
      } else {
        await api.notifyCreateChannel(body)
      }
      setDraft(null)
      setNote({ tone: 'success', text: '通道已保存', scope: 'channels' })
      channels.reload()
      meta.reload()
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err), scope: 'channels' })
    } finally {
      setBusy(false)
    }
  }

  async function removeChannel(ch: NotifyChannel) {
    const ok = await confirm({ title: `删除通道「${ch.name}」？`, description: '删除后该通道不再接收任何通知，投递历史保留。', destructive: true })
    if (!ok) return
    setBusy(true)
    try {
      await api.notifyDeleteChannel(ch.id)
      channels.reload()
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err), scope: 'channels' })
    } finally {
      setBusy(false)
    }
  }

  async function testChannel(ch: NotifyChannel) {
    setNote(null)
    setBusy(true)
    try {
      await api.notifyTestChannel(ch.id)
      setNote({ tone: 'success', text: `测试消息已发往「${ch.name}」`, scope: 'channels' })
    } catch (err) {
      setNote({ tone: 'destructive', text: `测试发送失败：${err instanceof Error ? err.message : String(err)}`, scope: 'channels' })
    } finally {
      setBusy(false)
    }
  }

  async function toggleChannel(ch: NotifyChannel, enabled: boolean) {
    setBusy(true)
    try {
      // 回传整条通道：服务端按「显式提交才改」处理，部分提交会清空未提交字段。
      await api.notifyUpdateChannel(ch.id, { ...ch, enabled })
      channels.reload()
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err), scope: 'channels' })
    } finally {
      setBusy(false)
    }
  }

  async function retryDelivery(d: NotifyDelivery) {
    setBusy(true)
    try {
      await api.notifyRetryDelivery(d.id)
      deliveries.reload()
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err), scope: 'deliveries' })
    } finally {
      setBusy(false)
    }
  }

  async function saveSettings() {
    if (!settings) return
    setBusy(true)
    setNote(null)
    try {
      await api.notifySaveSettings({
        enabled: settings.enabled,
        base_url: settings.base_url,
        digest_minutes: Number(settings.digest_minutes) || undefined,
      })
      setNote({ tone: 'success', text: '全局设置已保存', scope: 'settings' })
      meta.reload()
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err), scope: 'settings' })
    } finally {
      setBusy(false)
    }
  }

  const stats = meta.data?.stats
  // 合并进应用目录后仍是同一份实现；页级 tab 条由 Applications 提供。
  return (
    <Page
      title="应用目录"
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => { channels.reload(); deliveries.reload(); meta.reload() }} disabled={channels.loading}>
            <RefreshCw aria-hidden="true" className="size-4" /> 刷新
          </Button>
          <Button size="sm" onClick={openCreate} disabled={!meta.data}>
            <Plus aria-hidden="true" className="size-4" /> 添加通道
          </Button>
        </>
      }
      meta={stats ? (
        <span className="font-mono text-meta text-ink-3">
          待发 {stats.pending} · 已送达 {stats.sent} · 失败 {stats.failed}
          {stats.dropped > 0 ? ` · 队列溢出丢弃 ${stats.dropped}` : ''}
        </span>
      ) : null}
      className="flex flex-col gap-5"
    >
      {/* 错误条放进内容列：居中列里的卡片与它共用一条左缘。 */}
      {meta.error && (
        <Callout tone="destructive" className="mb-3">
          通知配置读取失败：{meta.error}
        </Callout>
      )}

      <div className="flex flex-col gap-5">
      {settings && (
        <Panel title="全局设置">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex items-center gap-3">
              <Switch checked={settings.enabled} onCheckedChange={(v) => setSettings({ ...settings, enabled: v })} aria-label="启用通知推送" />
              <span className="text-ui">启用推送</span>
            </div>
            <Field label="汇总周期（分钟）">
              <Input type="number" min={1} max={1440} value={settings.digest_minutes}
                onChange={(e) => setSettings({ ...settings, digest_minutes: Number(e.target.value) })} />
            </Field>
            <Field label="面板回链地址" hint="留空则不带链接" className="sm:col-span-2">
              <Input value={settings.base_url} onChange={(e) => setSettings({ ...settings, base_url: e.target.value })} placeholder="https://…" />
            </Field>
            <div>
              <Button variant="outline" onClick={saveSettings} disabled={busy}>保存设置</Button>
            </div>
          </div>
          {note?.scope === 'settings' && (
            <Callout tone={note.tone === 'success' ? 'success' : 'destructive'} className="mt-3">
              {note.text}
            </Callout>
          )}
        </Panel>
      )}

      <ImConfigPanel channels={channels.data ?? []} onEditChannel={openEdit} focus={focus} />

      <Panel title="通知通道" extra={<span className="text-caption text-ink-3">{channels.data?.length ?? 0} 个通道</span>}>
        {note?.scope === 'channels' && (
          <Callout tone={note.tone === 'success' ? 'success' : 'destructive'} className="mb-3">
            {note.text}
          </Callout>
        )}
        {channels.loading && !channels.data ? (
          <SkeletonList count={3} />
        ) : (channels.data?.length ?? 0) === 0 ? (
          <EmptyState icon={Bell} title="还没有通知通道" />
        ) : (
          <div className="grid gap-2">
            {(channels.data ?? []).map((ch) => (
              <div key={ch.id} className="flex flex-col gap-3 rounded-md border border-hairline p-3 sm:flex-row sm:items-start sm:justify-between">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2 text-ui font-medium">
                    {ch.name}
                    <Badge variant="outline" size="sm">{kindLabel(ch.kind)}</Badge>
                    <Badge variant={ch.mode === 'digest' ? 'info' : 'muted'} size="sm">{ch.mode === 'digest' ? '汇总' : '实时'}</Badge>
                    {!ch.enabled && <Badge variant="muted" size="sm">已停用</Badge>}
                  </div>
                  <div className="mt-1 truncate text-caption text-ink-3">{eventsSummary(ch, eventKinds)}</div>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <Switch checked={ch.enabled} onCheckedChange={(v) => toggleChannel(ch, v)} disabled={busy} aria-label={`启用通道 ${ch.name}`} />
                  <Button size="xs" variant="outline" onClick={() => testChannel(ch)} disabled={busy}>
                    <Send aria-hidden="true" className="size-3.5" /> 测试
                  </Button>
                  <Button size="xs" variant="outline" onClick={() => openEdit(ch)}>编辑</Button>
                  <Button size="xs" variant="ghost" onClick={() => removeChannel(ch)} disabled={busy} aria-label={`删除通道 ${ch.name}`}>
                    <Trash2 aria-hidden="true" className="size-3.5" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </Panel>

      <Panel title="投递历史">
        {note?.scope === 'deliveries' && (
          <Callout tone={note.tone === 'success' ? 'success' : 'destructive'} className="mb-3">
            {note.text}
          </Callout>
        )}
        {deliveries.loading && !deliveries.data ? (
          <SkeletonList count={3} />
        ) : (deliveries.data?.length ?? 0) === 0 ? (
          <EmptyState icon={Bell} title="暂无投递记录" />
        ) : (
          <div className="divide-y">
            {(deliveries.data ?? []).slice(0, 100).map((d) => {
              const badge = STATE_BADGE[d.state]
              return (
                <div key={d.id} className="flex items-start justify-between gap-3 py-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2 text-ui font-medium">
                      <Badge variant={badge.variant} size="sm">{badge.label}</Badge>
                      {d.title}
                    </div>
                    <div className="mt-1 truncate text-caption text-ink-3">
                      {`${d.event_label} · ${d.channel_name}${d.project ? ` · ${d.project}` : ''} · 尝试 ${d.attempts} 次${d.last_error ? ` · ${d.last_error}` : ''}`}
                    </div>
                  </div>
                  {d.state === 'failed' && (
                    <Button size="xs" variant="outline" onClick={() => retryDelivery(d)} disabled={busy}>重试</Button>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </Panel>

      {draft && (
        <ChannelDialog draft={draft} setDraft={setDraft} eventKinds={eventKinds} kindLabel={kindLabel}
          eventDetails={meta.data?.event_details ?? {}}
          busy={busy} onSave={saveDraft} onClose={() => setDraft(null)} />
      )}
      </div>
    </Page>
  )
}

function eventsSummary(ch: NotifyChannel, kinds: { id: string; label: string }[]): string {
  if (!ch.events || ch.events.length === 0) return '接收全部通知内容'
  const labels = ch.events.map((id) => kinds.find((k) => k.id === id)?.label ?? id)
  const extra = ch.min_severity
    ? `（${SEVERITY_OPTIONS.find((o) => o.value === ch.min_severity)?.label ?? ch.min_severity}）`
    : ''
  return `接收：${labels.join('、')}${extra}`
}

interface DialogProps {
  draft: Draft
  setDraft: (d: Draft) => void
  eventKinds: { id: string; label: string }[]
  kindLabel: (id: string) => string
  /** 每个通知内容类型的细分项；空表示该类型没有可选项。 */
  eventDetails: Record<string, { key: string; label: string }[]>
  busy: boolean
  onSave: () => void
  onClose: () => void
}

function ChannelDialog({ draft, setDraft, eventKinds, kindLabel, eventDetails, busy, onSave, onClose }: DialogProps) {
  // 只渲染当前接入方式（或其他条件）命中的字段。
  const defs = (CHANNEL_FIELDS[draft.kind] ?? []).filter((def) => !def.when || def.when(draft.config))
  const kindsById = useMemo(() => new Map(eventKinds.map((k) => [k.id, k.label])), [eventKinds])
  const patch = (p: Partial<Draft>) => setDraft({ ...draft, ...p })
  const setConfig = (key: string, value: string) => patch({ config: { ...draft.config, [key]: value } })
  const githubDetails = eventDetails.github_finding ?? []

  function toggleEvent(id: string, on: boolean) {
    const next = on ? [...draft.events, id] : draft.events.filter((e) => e !== id)
    // 取消勾选「GitHub 情报」时一并清掉它自己的细分项。
    patch({ events: next, details: id === 'github_finding' && !on ? [] : draft.details })
  }

  function toggleDetail(key: string, on: boolean) {
    patch({ details: on ? [...draft.details, key] : draft.details.filter((d) => d !== key) })
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="max-h-[85vh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{draft.id ? `编辑通道 · ${draft.name}` : '添加通知通道'}</DialogTitle>
        </DialogHeader>

        <div className="grid gap-4">
          <Field label="名称">
            <Input value={draft.name} onChange={(e) => patch({ name: e.target.value })} placeholder="例如：安全告警群" />
          </Field>
          <Field label="通道类型" hint={draft.id ? '通道类型不可更改' : undefined}>
            <Select value={draft.kind} onValueChange={(v) => patch({ kind: v })} disabled={Boolean(draft.id)}>
              <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                {eventKinds.length >= 0 && Object.keys(CHANNEL_FIELDS).map((k) => (
                  <SelectItem key={k} value={k}>{kindLabel(k)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>

        <div className="grid gap-4">
          {defs.map((def) => (
            <ConfigField key={def.key} def={def} value={draft.config[def.key] ?? ''} onChange={(v) => setConfig(def.key, v)} />
          ))}

          <Field label="接收的通知内容" hint="全部不勾 = 接收全部">
            <div className="grid gap-2 rounded-md border p-3 sm:grid-cols-2">
              {eventKinds.map((k) => (
                <label key={k.id} className="flex items-center gap-2 text-ui">
                  <Checkbox
                    checked={draft.events.includes(k.id)}
                    onCheckedChange={(v) => toggleEvent(k.id, v === true)}
                    aria-label={`接收 ${k.label}`}
                  />
                  {k.label}
                </label>
              ))}
            </div>
          </Field>

          {draft.events.includes('github_finding') && githubDetails.length > 0 && (
            <Field label="通知内容" hint="全部不勾 = 带上全部内容">
              <div className="grid gap-2 rounded-md border p-3 sm:grid-cols-2">
                {githubDetails.map((item) => (
                  <label key={item.key} className="flex items-center gap-2 text-ui">
                    <Checkbox
                      checked={draft.details.includes(item.key)}
                      onCheckedChange={(v) => toggleDetail(item.key, v === true)}
                      aria-label={`通知内容 ${item.label}`}
                    />
                    {item.label}
                  </label>
                ))}
              </div>
            </Field>
          )}

          {draft.events.includes('vuln_recorded') && (
            <Field label="漏洞级别门槛" hint="仅对「漏洞入库」生效">
              <Select value={draft.min_severity} onValueChange={(v) => patch({ min_severity: v })}>
                <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {SEVERITY_OPTIONS.map((o) => (
                    <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          )}

          <div className="grid grid-cols-2 gap-4">
            <Field label="投递模式" hint="实时=逐条即发；汇总=攒批合并">
              <Select value={draft.mode} onValueChange={(v) => patch({ mode: v as Draft['mode'] })}>
                <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="realtime">实时</SelectItem>
                  <SelectItem value="digest">汇总</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field label="限流（条/分钟）" hint="0=使用该渠道的默认限流；Webhook 默认不限">
              <Input type="number" min={0} value={draft.rate_per_min}
                onChange={(e) => patch({ rate_per_min: Number(e.target.value) || 0 })} />
            </Field>
          </div>
          <div className="flex items-center gap-3">
            <Switch checked={draft.enabled} onCheckedChange={(v) => patch({ enabled: v })} aria-label="启用通道" />
            <span className="text-ui">启用通道</span>
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>取消</Button>
          <Button onClick={onSave} loading={busy} loadingLabel="保存">
            保存
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function ConfigField({ def, value, onChange }: { def: ChannelFieldDef; value: string; onChange: (v: string) => void }) {
  const common = { value, onChange: (e: { target: { value: string } }) => onChange(e.target.value), placeholder: def.placeholder }
  return (
    <Field label={def.label} hint={def.hint}>
      {def.type === 'textarea' ? (
        <Textarea rows={3} {...common} />
      ) : def.type === 'select' ? (
        <Select value={value || def.options?.[0]?.value || ''} onValueChange={onChange}>
          <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
          <SelectContent>
            {(def.options ?? []).map((o) => (
              <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>
            ))}
          </SelectContent>
        </Select>
      ) : (
        <Input type={def.type === 'password' ? 'password' : def.type === 'number' ? 'number' : 'text'} {...common} />
      )}
    </Field>
  )
}
