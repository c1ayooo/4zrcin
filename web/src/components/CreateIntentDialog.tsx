import { useRef, useState } from 'react'
import { Plus, Wrench, X } from 'lucide-react'
import {
  Button,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SubmitButton,
  TagPicker,
  Textarea,
  type SubmitPhase,
} from '@cyber/ui'
import { useSessionState } from '@/lib/session-state'
import { navigate } from '@/lib/navigation'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'

/** How long the success tick stays on the button before the dialog closes. */
const SUCCESS_HOLD_MS = 280

/** The one way to add work: an intent is the unit the executor receives. */
export function CreateIntentDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  onCreated: (id: string) => void
}) {
  const [title, setTitle] = useSessionState('intent.title', '')
  const [description, setDescription] = useSessionState('intent.description', '')
  const [evalText, setEvalText] = useSessionState('intent.eval', '')
  const [acceptMode, setAcceptMode] = useSessionState<'all' | 'any'>('intent.accept.mode', 'all')
  const [criteria, setCriteria] = useSessionState<{ id: string; text: string }[]>('intent.accept.criteria', [])
  const [skills, setSkills] = useSessionState<string[]>('intent.skills', [])
  const [phase, setPhase] = useState<SubmitPhase>('idle')
  const [nodeID,setNodeID]=useSessionState('intent.node','default')
  const [error, setError] = useState('')
  const nodes = useLoad(api.nodes, [open])
  // 技能库在对话框打开时读一次：派发按目录名解析，列表来自实例技能库。
  const library = useLoad(api.skills, [open])
  const bound = (nodes.data?.nodes ?? []).filter((n) => n.bound)

  const input = useRef<HTMLTextAreaElement>(null)
  const submitting = useRef(false)
  const [invalid, setInvalid] = useState(false)
  const checking = nodes.loading || nodes.refreshing
  const dependencyError = nodes.error
  const missing = invalid && !title.trim() && !description.trim()
  // The choice is persisted per tab: the node may have been unbound since, and the
  // server rejects a dispatch to an unbound node (nodes.go checkNode).
  const nodeReady = nodeID === 'default' || bound.some((n) => n.id === nodeID)
  const ready = !checking && !dependencyError && bound.length > 0 && nodeReady
  const busy = phase !== 'idle'
  // 已删掉的技能不再出现在列表里，选择里残留的旧名字在提交时过滤掉——派发端
  // 对选中的技能逐个解析，缺一个会拒绝整轮。
  const availableSkills = library.data ?? []
  const selectedSkills = skills.filter((name) => availableSkills.some((s) => s.name === name))

  async function submit() {
    if (submitting.current || !ready) return
    if (!title.trim() && !description.trim()) {
      setInvalid(true)
      input.current?.focus()
      return
    }
    const cleanCriteria = criteria.filter((c) => c.text.trim())
    if (cleanCriteria.length > 50) {
      setError('验收清单最多 50 项')
      return
    }
    submitting.current = true
    setPhase('loading')
    setError('')
    try {
      const created = await api.createIntent({
        title: title.trim(),
        description: description.trim(),
        eval: evalText.trim() || undefined,
        acceptance: cleanCriteria.length > 0 ? {
          mode: acceptMode,
          criteria: cleanCriteria.map((c, i) => ({ id: c.id.trim() || `c${i + 1}`, text: c.text.trim() })),
        } : undefined,
        skills: selectedSkills.length > 0 ? selectedSkills : undefined,
        // Authorization and prohibitions live in the project brief + built-in
        // constraints; an intent does not carry its own scope document.
        node: nodeID==='default'?undefined:nodeID,

      })
      setPhase('success')
      await new Promise((resolve) => setTimeout(resolve, SUCCESS_HOLD_MS))
      setTitle('')
      setDescription('')
      setEvalText('')
      setAcceptMode('all')
      setCriteria([])
      setSkills([])
      setNodeID('default')
      onOpenChange(false)
      onCreated(created.id)
    } catch (e) {
      setPhase('idle')
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      submitting.current = false
      setPhase((current) => (current === 'success' ? 'idle' : current))
    }
  }

  function setCriterion(index: number, patch: Partial<{ id: string; text: string }>) {
    setCriteria((prev) => prev.map((item, i) => (i === index ? { ...item, ...patch } : item)))
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-h-[90dvh] max-w-lg overflow-y-auto overscroll-contain" aria-busy={busy} onKeyDown={(e) => {
        if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) { e.preventDefault(); void submit() }
      }}>
        <DialogHeader>
          <DialogTitle>新建意图</DialogTitle>
          <DialogDescription>
            写清要验证的问题；范围与约束由项目简报负责。
          </DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <Field label="标题（可选）" hint="留空则自动取问题的第一句">
            <Input
              disabled={busy}
              enterKeyHint="next"
              value={title}
              onChange={(e) => { setTitle(e.target.value); if (invalid) setInvalid(false) }}
              placeholder="例如：验证 /admin 越权读取订单"
            />
          </Field>
          <Field
            label="要验证什么"
            hint={missing ? undefined : '不写授权边界'}
            error={missing ? '标题或问题至少填一个' : undefined}
          >
            <Textarea
              ref={input}
              autoFocus
              disabled={busy}
              aria-label="要验证什么"
              aria-invalid={missing || undefined}
              data-user-invalid={missing ? 'true' : undefined}
              enterKeyHint="done"
              rows={4}
              value={description}
              onChange={(e) => { setDescription(e.target.value); if (invalid) setInvalid(false) }}
              onBlur={() => { if (!title.trim() && !description.trim()) setInvalid(true) }}
              placeholder="普通用户能否直接读取他人订单？"
            />
          </Field>
          <Field label="验收标准（可选）" hint="填了启用评估器，留空不评估">
            <Textarea
              disabled={busy}
              rows={3}
              value={evalText}
              onChange={(e) => setEvalText(e.target.value)}
              placeholder="例如：拿到 /admin 的 200 响应原文"
              className="text-caption"
            />
          </Field>

          {/* The checklist is a set of independent groups: each row is one
              verifiable item, and the counting mode only exists once there is a
              list to count — showing it above an empty list asked the operator to
              choose a denominator for nothing. */}
          <fieldset className="min-w-0 space-y-2">
            <legend className="mb-1.5 text-caption font-medium text-ink-2">验收清单（可选）</legend>
            {criteria.length === 0 ? (
              <Button
                type="button"
                size="sm"
                variant="outline"
                className="w-full justify-center border-dashed"
                disabled={busy}
                onClick={() => setCriteria([{ id: 'c1', text: '' }])}
              >
                <Plus aria-hidden="true" className="size-3.5" /> 加一项
              </Button>
            ) : (
              <>
                <ol className="space-y-2" aria-label="验收清单项">
                  {criteria.map((criterion, index) => (
                    <li
                      key={index}
                      className="zrcin-view-enter rounded-lg border border-hairline bg-surface-2/30 p-2"
                    >
                      <div className="mb-1.5 flex items-center gap-2">
                        <span className="font-mono text-meta text-ink-3">
                          {criterion.id.trim() || `c${index + 1}`}
                        </span>
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          className="ml-auto text-ink-3 hover:text-destructive"
                          aria-label={`删除第 ${index + 1} 项`}
                          disabled={busy}
                          onClick={() => setCriteria((prev) => prev.filter((_, i) => i !== index))}
                        >
                          <X aria-hidden="true" className="size-3.5" />
                        </Button>
                      </div>
                      <div className="flex items-center gap-1.5">
                        <Input
                          disabled={busy}
                          aria-label={`第 ${index + 1} 项标识`}
                          className="w-20 font-mono text-caption"
                          value={criterion.id}
                          onChange={(e) => setCriterion(index, { id: e.target.value })}
                          placeholder={`c${index + 1}`}
                        />
                        <Input
                          disabled={busy}
                          aria-label={`第 ${index + 1} 项标准`}
                          className="min-w-0 flex-1 text-caption"
                          value={criterion.text}
                          onChange={(e) => setCriterion(index, { text: e.target.value })}
                          placeholder="这一项怎样算达成"
                        />
                      </div>
                    </li>
                  ))}
                </ol>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={busy}
                    onClick={() => setCriteria((prev) => [...prev, { id: `c${prev.length + 1}`, text: '' }])}
                  >
                    <Plus aria-hidden="true" className="size-3.5" /> 加一项
                  </Button>
                  <div className="ml-auto flex items-center gap-2">
                    <span className="text-meta text-ink-3">口径</span>
                    <Select value={acceptMode} onValueChange={(v) => setAcceptMode(v as 'all' | 'any')}>
                      <SelectTrigger className="w-40" aria-label="清单口径"><SelectValue /></SelectTrigger>
                      <SelectContent>
                        <SelectItem value="all">逐项（分母=成员数）</SelectItem>
                        <SelectItem value="any">存在性（不定义总量）</SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>
              </>
            )}
          </fieldset>

          {availableSkills.length > 0 && (
            <Field label="技能（可选）" hint="选中整目录交给这一步的executor；留空不带。">
              <TagPicker
                label="技能"
                placeholder="搜索技能"
                options={availableSkills.map((skill) => ({
                  value: skill.name,
                  label: skill.name,
                  description: skill.description,
                  icon: Wrench,
                }))}
                selected={selectedSkills}
                onChange={setSkills}
                disabled={busy}
              />
            </Field>
          )}

          {checking ? <p role="status" className="text-caption text-ink-3">正在检查执行器…</p> : dependencyError ? (
            <div role="alert" className="space-y-2 text-caption text-destructive">
              <p>暂时无法检查执行环境，输入已保留。请重试。</p>
              <Button size="xs" variant="outline" onClick={() => { nodes.reload() }}>重新检查</Button>
              <details><summary>错误详情</summary>{dependencyError}</details>
            </div>
          ) : bound.length === 0 ? (
            <div className="space-y-2 text-caption"><p>尚未绑定执行器，请检查本机宿主。</p><Button size="xs" variant="outline" onClick={() => { onOpenChange(false); navigate(`${window.location.pathname}?view=runtime&tab=executors`) }}>打开执行环境</Button></div>
          ) : (
            <div className="space-y-1.5 text-caption text-ink-3">
              <Select value={nodeID} onValueChange={setNodeID}><SelectTrigger aria-label="执行器"><SelectValue placeholder="执行器" /></SelectTrigger><SelectContent><SelectItem value="default">项目默认执行器</SelectItem>{bound.map(n=><SelectItem key={n.id} value={n.id}>{n.name||n.note||n.id}{n.online===false?'（离线）':''}</SelectItem>)}</SelectContent></Select>
              {!nodeReady && <p role="alert" className="text-destructive">原执行器已不可用，请重新选择。</p>}
            </div>
          )}
          {error && <div role="alert" className="text-caption text-destructive">创建失败，输入已保留，可重试。<details><summary>错误详情</summary>{error}</details></div>}
        </div>
        <DialogFooter className="items-center gap-2">
          <p className="mr-auto text-meta text-ink-3">Ctrl / ⌘ + Enter 创建</p>
          <Button variant="outline" disabled={busy} onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <SubmitButton
            phase={phase}
            idleLabel="创建"
            loadingLabel="创建中…"
            successLabel="已创建"
            disabled={!ready}
            onClick={submit}
          />
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
