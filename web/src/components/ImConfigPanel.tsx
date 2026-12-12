import { useEffect, useRef, useState, type ReactNode } from 'react'
import { RefreshCw, Send } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  Switch,
} from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import type { CollabPlatform } from '@/lib/app-catalog'
import { useLoad } from '@/lib/hooks'
import {
  IM_SECRET_MASK,
  imChatKey,
  imDraftFromView,
  imWriteBody,
  type IMDraft,
} from '@/lib/notify-fields'
import type { IMConfigView, IMPlatform, NotifyChannel } from '@/lib/types'

const PLATFORMS: { id: IMPlatform; label: string }[] = [
  { id: 'feishu', label: '飞书' },
  { id: 'dingtalk', label: '钉钉' },
  { id: 'telegram', label: 'Telegram' },
  { id: 'wecom', label: '企业微信' },
]

const statusVariant = (status: string): 'success' | 'destructive' | 'muted' =>
  status === '连接中' || status === '等待回调' ? 'success' : status === '已断开' ? 'destructive' : 'muted'

interface ImConfigPanelProps {
  /** 通知通道：飞书来源为通知通道时，卡片显示来源并复用既有编辑弹窗。 */
  channels?: NotifyChannel[]
  onEditChannel?: (ch: NotifyChannel) => void
  /** 从应用目录的办公协作卡片跳来时定位的平台：滚到该卡片并短暂高亮。 */
  focus?: CollabPlatform | null
}

/** 通知 tab 里的 IM 双向网关配置。四平台共用一份 notify.json；保存走
 *  PUT /api/notify/im，服务端停旧循环起新循环，进程不重启。 */
export function ImConfigPanel({ channels = [], onEditChannel, focus = null }: ImConfigPanelProps) {
  const view = useLoad(() => api.notifyIM(), [])
  const [draft, setDraft] = useState<IMDraft | null>(null)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<{ tone: 'success' | 'destructive'; text: string } | null>(null)
  const [testPlatform, setTestPlatform] = useState<IMPlatform>('feishu')
  const [testChat, setTestChat] = useState('')
  const [testText, setTestText] = useState('')
  const [newPlatform, setNewPlatform] = useState<IMPlatform>('feishu')
  const [newChat, setNewChat] = useState('')
  const [newProject, setNewProject] = useState('')
  const sectionRefs = useRef<Partial<Record<CollabPlatform, HTMLDivElement | null>>>({})
  const [highlight, setHighlight] = useState<CollabPlatform | null>(null)

  useEffect(() => {
    if (view.data && draft === null) setDraft(imDraftFromView(view.data))
  }, [view.data, draft])

  // 只在卡片都渲染出来之后定位一次；之后编辑表单不再回滚页面。
  const ready = draft !== null
  useEffect(() => {
    if (!focus || !ready) return
    // 高亮不依赖 DOM 节点：定位是尽力而为，渲染器不给宿主实例时（测试、
    // 服务端渲染）仍在对应卡片上标出「刚才点的是这里」。
    setHighlight(focus)
    const el = sectionRefs.current[focus]
    el?.scrollIntoView?.({ block: 'center' })
    el?.focus?.({ preventScroll: true })
    const timer = setTimeout(() => setHighlight(null), 2400)
    return () => clearTimeout(timer)
  }, [focus, ready])

  const projects = view.data?.projects ?? []
  const status = view.data?.status ?? {}
  const sourceChannel = channels.find((ch) => ch.id === view.data?.feishu?.source_channel_id)
  const bindings = Object.entries(draft?.bindings ?? {}).sort(([a], [b]) => a.localeCompare(b))
  const enabledCount = draft
    ? [draft.feishu.enabled, draft.dingtalk.enabled, draft.telegram.enabled, draft.wecom.enabled].filter(Boolean).length
    : 0

  function patch<K extends keyof IMDraft>(section: K, values: Partial<IMDraft[K]>) {
    setDraft((prev) => prev ? { ...prev, [section]: { ...prev[section], ...values } } : prev)
  }
  function setBinding(key: string, project: string) {
    setDraft((prev) => prev ? { ...prev, bindings: { ...prev.bindings, [key]: project } } : prev)
  }
  function removeBinding(key: string) {
    setDraft((prev) => {
      if (!prev) return prev
      const next = { ...prev.bindings }
      delete next[key]
      return { ...prev, bindings: next }
    })
  }
  function addBinding() {
    const chat = newChat.trim()
    if (!chat) {
      setNote({ tone: 'destructive', text: '聊天 ID 不能为空' })
      return
    }
    if (!newProject) {
      setNote({ tone: 'destructive', text: '先选一个项目' })
      return
    }
    const key = imChatKey(newPlatform, chat)
    setBinding(key, newProject)
    setNewChat('')
    setNewProject('')
    setNote({ tone: 'success', text: `已加入草稿：${key} → ${newProject}。点「保存配置」生效。` })
  }

  async function save() {
    if (!draft) return
    setBusy(true)
    setNote(null)
    try {
      const saved = await api.notifySaveIM(imWriteBody(draft))
      setDraft(imDraftFromView(saved))
      setNote({ tone: 'success', text: 'IM 配置已保存并生效' })
    } catch (err) {
      setNote({ tone: 'destructive', text: err instanceof Error ? err.message : String(err) })
    } finally {
      setBusy(false)
    }
  }

  async function sendTest() {
    if (!testChat.trim() || !testText.trim()) {
      setNote({ tone: 'destructive', text: '测试发送需要聊天 ID 和文本' })
      return
    }
    setBusy(true)
    setNote(null)
    try {
      await api.notifyTestIM({ platform: testPlatform, chat: testChat.trim(), text: testText.trim() })
      setNote({ tone: 'success', text: '测试消息已发出' })
    } catch (err) {
      setNote({ tone: 'destructive', text: `测试发送失败：${err instanceof Error ? err.message : String(err)}` })
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel
      title="IM 双向助手"
      extra={
        <div className="flex items-center gap-2">
          <span className="font-mono text-meta text-ink-3">{enabledCount}/4 已启用</span>
          <Button size="xs" variant="ghost" onClick={() => view.reload()} disabled={view.loading} aria-label="刷新 IM 配置">
            <RefreshCw aria-hidden="true" className="size-3.5" />
          </Button>
        </div>
      }
    >
      {view.error && <Callout tone="destructive" className="mb-3">IM 配置读取失败：{view.error}</Callout>}
      {note && <Callout tone={note.tone === 'success' ? 'success' : 'destructive'} className="mb-3">{note.text}</Callout>}
      {view.loading && !view.data ? (
        <SkeletonList count={3} />
      ) : !draft ? null : (
        <div className="grid gap-3">
          <ImSection platform="feishu" label="飞书" enabled={draft.feishu.enabled} status={status.feishu ?? ''} busy={busy}
            sectionRef={(el) => { sectionRefs.current.feishu = el }} highlighted={highlight === 'feishu'}
            onToggle={(v) => patch('feishu', { enabled: v })}>
            {draft.feishu.source === 'notify-channel' ? (
              <div className="col-span-full rounded-md border border-hairline bg-surface-1/40 p-3">
                <div className="flex flex-wrap items-center gap-2 text-ui text-ink-2">
                  来源：通知通道「{view.data?.feishu?.source_channel_name || '已配置通道'}」
                  {sourceChannel && onEditChannel && (
                    <Button size="xs" variant="outline" onClick={() => onEditChannel(sourceChannel)} disabled={busy}>
                      编辑通道配置
                    </Button>
                  )}
                </div>
                <div className="mt-1 text-caption text-ink-3">
                  App ID <span className="font-mono text-meta text-ink-2">{view.data?.feishu?.app_id || '—'}</span>
                  {' · '}密钥已配置，沿用通知表单，不在此重复填写
                </div>
                {view.data?.feishu?.app_secret_set === false && (
                  <div className="mt-1 text-caption text-destructive">通道密钥缺失，飞书 IM 无法连接</div>
                )}
              </div>
            ) : (
              <>
                <Field label="App ID"><Input value={draft.feishu.app_id} onChange={(e) => patch('feishu', { app_id: e.target.value })} placeholder="cli_…" /></Field>
                <SecretField label="App Secret" value={draft.feishu.app_secret} set={Boolean(view.data?.feishu?.app_secret_set)}
                  onChange={(v) => patch('feishu', { app_secret: v })} />
              </>
            )}
          </ImSection>

          <ImSection platform="dingtalk" label="钉钉" enabled={draft.dingtalk.enabled} status={status.dingtalk ?? ''} busy={busy}
            sectionRef={(el) => { sectionRefs.current.dingtalk = el }} highlighted={highlight === 'dingtalk'}
            onToggle={(v) => patch('dingtalk', { enabled: v })}>
            <Field label="Client ID"><Input value={draft.dingtalk.client_id} onChange={(e) => patch('dingtalk', { client_id: e.target.value })} /></Field>
            <SecretField label="Client Secret" value={draft.dingtalk.client_secret} set={Boolean(view.data?.dingtalk?.client_secret_set)}
              onChange={(v) => patch('dingtalk', { client_secret: v })} />
          </ImSection>

          <ImSection platform="telegram" label="Telegram" enabled={draft.telegram.enabled} status={status.telegram ?? ''} busy={busy}
            onToggle={(v) => patch('telegram', { enabled: v })}>
            <SecretField label="Bot Token" value={draft.telegram.bot_token} set={Boolean(view.data?.telegram?.bot_token_set)}
              onChange={(v) => patch('telegram', { bot_token: v })} />
            <Field label="代理地址" hint="可选，走 HTTP/SOCKS5 代理连接 Bot API">
              <Input value={draft.telegram.proxy} onChange={(e) => patch('telegram', { proxy: e.target.value })} placeholder="http://127.0.0.1:7890" />
            </Field>
          </ImSection>

          <ImSection platform="wecom" label="企业微信" enabled={draft.wecom.enabled} status={status.wecom ?? ''} busy={busy}
            sectionRef={(el) => { sectionRefs.current.wecom = el }} highlighted={highlight === 'wecom'}
            onToggle={(v) => patch('wecom', { enabled: v })}>
            <Field label="Corp ID"><Input value={draft.wecom.corp_id} onChange={(e) => patch('wecom', { corp_id: e.target.value })} /></Field>
            <SecretField label="Corp Secret" value={draft.wecom.corp_secret} set={Boolean(view.data?.wecom?.corp_secret_set)}
              onChange={(v) => patch('wecom', { corp_secret: v })} />
            <Field label="Agent ID">
              <Input type="number" value={draft.wecom.agent_id} onChange={(e) => patch('wecom', { agent_id: Number(e.target.value) || 0 })} />
            </Field>
            <SecretField label="回调 Token" value={draft.wecom.callback_token} set={Boolean(view.data?.wecom?.callback_token_set)}
              onChange={(v) => patch('wecom', { callback_token: v })} />
            <SecretField label="EncodingAESKey" value={draft.wecom.encoding_aes_key} set={Boolean(view.data?.wecom?.encoding_aes_key_set)}
              onChange={(v) => patch('wecom', { encoding_aes_key: v })} />
            <Field label="回调地址" hint="填入企业微信应用管理后台；Token / AESKey 由服务端校验">
              <Input value={view.data?.wecom?.callback_url ?? ''} readOnly />
            </Field>
          </ImSection>

          <div className="rounded-md border border-hairline p-3">
            <div className="text-ui font-medium">聊天绑定</div>
            <p className="mt-1 text-caption text-ink-3">一个聊天固定对应一个项目；IM 里可用 /project 查看与解绑。改动需点「保存配置」生效。</p>
            {bindings.length === 0 ? (
              <p className="mt-3 text-caption text-ink-3">暂无绑定</p>
            ) : (
              <div className="mt-3 divide-y">
                {bindings.map(([key, project]) => (
                  <div key={key} className="flex flex-wrap items-center gap-3 py-2">
                    <span className="min-w-0 flex-1 truncate font-mono text-meta text-ink-2">{key}</span>
                    <ProjectSelect value={project} projects={projects} busy={busy} onChange={(v) => setBinding(key, v)} />
                    <Button size="xs" variant="ghost" onClick={() => removeBinding(key)} disabled={busy} aria-label={`解绑 ${key}`}>
                      解绑
                    </Button>
                  </div>
                ))}
              </div>
            )}
            <div className="mt-3 grid gap-3 sm:grid-cols-3">
              <Field label="平台">
                <PlatformSelect value={newPlatform} onChange={setNewPlatform} busy={busy} />
              </Field>
              <Field label="聊天 ID" hint="飞书 oc_… / 钉钉会话 / Telegram chat id">
                <Input value={newChat} onChange={(e) => setNewChat(e.target.value)} placeholder="oc_…" />
              </Field>
              <Field label="项目">
                <ProjectSelect value={newProject} projects={projects} busy={busy} onChange={setNewProject} />
              </Field>
            </div>
            <div className="mt-2">
              <Button size="xs" variant="outline" onClick={addBinding} disabled={busy}>加入绑定</Button>
            </div>
          </div>

          <div className="rounded-md border border-hairline p-3">
            <div className="text-ui font-medium">测试发送</div>
            <div className="mt-3 grid gap-3 sm:grid-cols-3">
              <Field label="平台"><PlatformSelect value={testPlatform} onChange={setTestPlatform} busy={busy} /></Field>
              <Field label="聊天 ID"><Input value={testChat} onChange={(e) => setTestChat(e.target.value)} /></Field>
              <Field label="文本"><Input value={testText} onChange={(e) => setTestText(e.target.value)} placeholder="测试消息" /></Field>
            </div>
            <div className="mt-2">
              <Button size="xs" variant="outline" onClick={sendTest} loading={busy} loadingLabel="发送中">
                <Send aria-hidden="true" className="size-3.5" /> 发送测试
              </Button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-3 pt-1">
            <Button onClick={save} loading={busy} loadingLabel="保存中">保存配置</Button>
            <Button variant="outline" onClick={() => setDraft(null)} disabled={busy}>放弃改动</Button>
            <span className="text-caption text-ink-3">保存即停旧连接、起新连接，无需重启进程。</span>
          </div>
        </div>
      )}
    </Panel>
  )
}

function ImSection({ platform, label, enabled, status, busy, onToggle, sectionRef, highlighted, children }: {
  platform: IMPlatform
  label: string
  enabled: boolean
  status: string
  busy: boolean
  onToggle: (v: boolean) => void
  /** 应用目录跳过来时的定位点与短暂高亮；普通渲染不传，行为不变。 */
  sectionRef?: (el: HTMLDivElement | null) => void
  highlighted?: boolean
  children: ReactNode
}) {
  return (
    <div
      ref={sectionRef}
      tabIndex={sectionRef ? -1 : undefined}
      className={`rounded-md border border-hairline p-3 focus:outline-none ${highlighted ? 'ring-2 ring-ring/60' : ''}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-ui font-medium">
          <Switch checked={enabled} onCheckedChange={onToggle} disabled={busy} aria-label={`启用 ${label} IM`} />
          {label}
          <Badge variant={statusVariant(status)} size="sm">{status || (enabled ? '未报告' : '已停用')}</Badge>
        </div>
        <span className="font-mono text-meta text-ink-3">{platform}</span>
      </div>
      {enabled && <div className="mt-3 grid gap-3 border-t border-hairline pt-3 sm:grid-cols-2">{children}</div>}
    </div>
  )
}

function SecretField({ label, value, set, onChange }: {
  label: string
  value: string
  set: boolean
  onChange: (v: string) => void
}) {
  return (
    <Field label={label} hint={set ? `已保存：${IM_SECRET_MASK} 保留原值，清空即删除` : undefined}>
      <Input type="password" value={value} onChange={(e) => onChange(e.target.value)} autoComplete="off" />
    </Field>
  )
}

function PlatformSelect({ value, onChange, busy }: {
  value: IMPlatform
  onChange: (v: IMPlatform) => void
  busy: boolean
}) {
  return (
    <Select value={value} onValueChange={(v) => onChange(v as IMPlatform)} disabled={busy}>
      <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
      <SelectContent>
        {PLATFORMS.map((p) => <SelectItem key={p.id} value={p.id}>{p.label}</SelectItem>)}
      </SelectContent>
    </Select>
  )
}

function ProjectSelect({ value, projects, busy, onChange }: {
  value: string
  projects: IMConfigView['projects']
  busy: boolean
  onChange: (v: string) => void
}) {
  const known = projects.some((p) => p.id === value)
  return (
    <Select value={value} onValueChange={onChange} disabled={busy}>
      <SelectTrigger className="w-full"><SelectValue placeholder="选择项目" /></SelectTrigger>
      <SelectContent>
        {value && !known && <SelectItem value={value}>{value}（不在项目列表）</SelectItem>}
        {projects.map((p) => <SelectItem key={p.id} value={p.id}>{p.name || p.id}</SelectItem>)}
      </SelectContent>
    </Select>
  )
}
