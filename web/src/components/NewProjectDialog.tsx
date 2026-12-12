// Operator-authored bootstrap: a display name, the starting point (起点), the
// end state (终点), and the built-in constraint document.
//
// The name is only a display name: the directory id is a short random id
// (p-xxxxxxxx) decoupled from it, so renaming a project never moves its
// directory. 起点 becomes the project brief (scope); 终点 becomes the project's
// single endpoint goal at creation time — the commander never derives or splits
// either one. The standing constraints are a prefilled document the operator may
// edit or cancel (it becomes the project description).
//
// The form is three steps because it carries two long texts plus options: one
// scrolling column hid the submit button and made a required field easy to miss.
// Step 1 is naming and the scenario cards, step 2 the two required texts, step 3
// the documents and options that are safe to leave alone. Required fields are
// checked when leaving their step, so an error lands on the field the operator
// is looking at instead of on a hidden one.
import { useEffect, useRef, useState } from 'react'
import { Crosshair, PenLine, ScanSearch } from 'lucide-react'
import {
  Button,
  Callout,
  ChoiceCards,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  Field,
  Input,
  Steps,
  SubmitButton,
  Switch,
  Textarea,
  type ChoiceCardOption,
  type SubmitPhase,
} from '@cyber/ui'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import { DEFAULT_PROJECT_CONSTRAINTS, projectDescriptionDraft } from '@/lib/project-defaults'
import { PROJECT_SCENARIOS, scenarioPreset, type ProjectScenario } from '@/lib/project-scenarios'
import { durationLabel } from '@/lib/settings'
import type { CreateProjectOptions } from '@/lib/types'

type RequiredField = 'name' | 'start' | 'end'

const REQUIRED_FIELDS: { field: RequiredField; message: string }[] = [
  { field: 'name', message: '项目名称不能为空：请填写一个显示名（不能用空白）。' },
  { field: 'start', message: '先写起点：它是项目简报，统领授权范围与已知状态。' },
  { field: 'end', message: '终点必填：它要能判断这次测试是否完成。' },
]

const STEPS = [
  { id: 'basics', label: '项目' },
  { id: 'texts', label: '起点与终点' },
  { id: 'policy', label: '约束与选项' },
] as const

/** Which step owns a required field; a failed check jumps back to it. */
const STEP_OF: Record<RequiredField, number> = { name: 0, start: 1, end: 1 }

// The scenario cards: two presets plus a blank start. The blank card is the
// default so opening the dialog still chooses nothing (a scenario never becomes
// policy — it only fills the two texts).
const SCENARIO_ICONS = { 'red-team': Crosshair, 'daily-pentest': ScanSearch } as const

/** How long the success tick stays on the button before the page changes. */
const SUCCESS_HOLD_MS = 320

export function NewProjectDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (v: boolean) => void
  onCreated?: () => void
}) {
  // The display name: required, and the only thing a rename would change.
  const [projectName, setProjectName] = useState('')
  // Where we start: becomes the project brief.
  const [start, setStart] = useState('')
  // What "done" means: becomes the project's single endpoint goal.
  const [end, setEnd] = useState('')
  // The built-in constraint document is on by default, editable, and can be
  // cancelled (off = no description); turning it back on restores the default.
  const [constraintsOn, setConstraintsOn] = useState(true)
  const [constraints, setConstraints] = useState(DEFAULT_PROJECT_CONSTRAINTS)
  // The scenario whose texts the two fields currently carry, if any. It is only
  // a shortcut: editing either field takes the card back to "not applied".
  const [scenarioID, setScenarioID] = useState<string | null>(null)
  // Project options, applied before the first dispatch. Without them the operator
  // had to create the project, pause it, edit settings and resume — and the first
  // round already ran under the wrong defaults.
  const [maxRuns, setMaxRuns] = useState('')
  const [roundTimeout, setRoundTimeout] = useState('')
  const [maxRunsError, setMaxRunsError] = useState('')
  // Instance defaults, so the hints can name the number instead of saying
  // "follow the instance" and leaving the operator to guess it.
  const index = useLoad(api.projectIndex, [])
  const instanceMaxRuns = index.data?.max_runs
  const instanceRoundTimeout = index.data?.round_timeout_seconds
  const [step, setStep] = useState(0)
  // Errors belong to an attempt, not to every keystroke: they show after the
  // operator tries to leave the step (or submits) and clear as the field is
  // filled. `touched` keeps a field's error visible after it loses focus empty.
  const [errorsVisible, setErrorsVisible] = useState(false)
  const [touched, setTouched] = useState<Partial<Record<RequiredField, boolean>>>({})
  const [phase, setPhase] = useState<{ action: 'run' | 'create'; state: SubmitPhase } | null>(null)
  const [error, setError] = useState('')
  const nameRef = useRef<HTMLInputElement>(null)
  const startRef = useRef<HTMLTextAreaElement>(null)
  const endRef = useRef<HTMLTextAreaElement>(null)
  const busy = phase !== null

  useEffect(() => {
    if (open) {
      setStep(0)
      setErrorsVisible(false)
      setTouched({})
      setPhase(null)
      setMaxRunsError('')
      setError('')
    }
  }, [open])

  const constraintsEdited = constraints !== DEFAULT_PROJECT_CONSTRAINTS

  /** The card is lit only while the fields still carry that scenario's text. */
  const activeScenario = scenarioID ? PROJECT_SCENARIOS.find((scenario) => {
    if (scenario.id !== scenarioID) return false
    const preset = scenarioPreset(scenario)
    return Boolean(preset) && start === preset!.start && end === preset!.statement
  }) : undefined

  const scenarioOptions: ChoiceCardOption[] = [
    {
      value: '',
      title: '空白开始',
      description: '自己写起点与终点。',
      icon: PenLine,
    },
    ...PROJECT_SCENARIOS.map((scenario) => ({
      value: scenario.id,
      title: scenario.label,
      description: scenario.hint,
      icon: SCENARIO_ICONS[scenario.id as keyof typeof SCENARIO_ICONS],
      attributes: { 'data-project-scenario': scenario.id },
    })),
  ]

  const missing = (field: RequiredField) =>
    field === 'name' ? !projectName.trim() : field === 'start' ? !start.trim() : !end.trim()
  const showError = (field: RequiredField) => (errorsVisible || touched[field]) && missing(field)
  const messageFor = (field: RequiredField) => REQUIRED_FIELDS.find((rule) => rule.field === field)!.message

  /** First failing required field, in visual order, or null when complete. */
  function firstProblem(): RequiredField | null {
    return REQUIRED_FIELDS.find((rule) => missing(rule.field))?.field ?? null
  }

  function focusField(field: RequiredField) {
    if (field === 'name') nameRef.current?.focus()
    else if (field === 'start') startRef.current?.focus()
    else endRef.current?.focus()
  }

  /**
   * The card is a toggle, not a one-way fill. Pressing the lit one clears 起点 and
   * 终点 and returns to "no scenario"; pressing another fills from its preset.
   *
   * A scenario is starting text, not policy: it never turns 内置约束 on or off,
   * never widens what 起点 authorises, and never touches pause/resume. That
   * document belongs to whoever runs the engagement.
   */
  function applyScenario(next: string) {
    if (next === '') {
      // The blank card is the resting state: pressing it never wipes text the
      // operator typed by hand (only an applied scenario is cleared).
      if (scenarioID) {
        setScenarioID(null)
        setStart('')
        setEnd('')
      }
      return
    }
    const scenario = PROJECT_SCENARIOS.find((item) => item.id === next) as ProjectScenario | undefined
    if (!scenario) return
    if (activeScenario?.id === scenario.id) {
      setScenarioID(null)
      setStart('')
      setEnd('')
      return
    }
    const preset = scenarioPreset(scenario)
    if (!preset) return
    setScenarioID(scenario.id)
    setStart(preset.start)
    setEnd(preset.statement)
  }

  function toggleConstraints(on: boolean) {
    setConstraintsOn(on)
    setConstraints(on ? DEFAULT_PROJECT_CONSTRAINTS : '')
  }

  /** Leave the current step, or flag the field that blocks it. */
  function goNext() {
    if (step === 0) {
      if (missing('name')) {
        setErrorsVisible(true)
        nameRef.current?.focus()
        return
      }
      setStep(1)
      return
    }
    if (step === 1) {
      const problem = firstProblem()
      if (problem) {
        setErrorsVisible(true)
        focusField(problem)
        return
      }
      setStep(2)
    }
  }

  async function submit(run: boolean) {
    if (busy) return
    const problem = firstProblem()
    if (problem) {
      setErrorsVisible(true)
      setStep(STEP_OF[problem])
      // The field lives on the step that is about to render.
      setTimeout(() => focusField(problem), 0)
      return
    }
    // Concurrency is the one option this form can reject locally; the request
    // would otherwise fail with a payload-level message and no field to land on.
    const runs = maxRuns.trim()
    if (runs && !/^\d+$/.test(runs)) {
      setMaxRunsError('executor并发必须是非负整数；留空表示跟随实例。')
      return
    }
    setMaxRunsError('')
    setError('')
    setPhase({ action: run ? 'run' : 'create', state: 'loading' })
    try {
      // Only the keys the operator actually changed are sent: an empty field
      // means "inherit the instance", which is what an absent key already does.
      // `start` always rides along: it is the 创建并开始 / 只创建 choice, and the
      // server creates a dormant project for false so no watchdog sweep can run a
      // round the operator did not ask for.
      const options: CreateProjectOptions = { start: run }
      if (runs) options.max_runs = Number(runs)
      if (roundTimeout.trim()) options.round_timeout = roundTimeout.trim()
      const created = await api.createProject(
        projectName.trim(),
        start.trim(),
        end.trim(),
        projectDescriptionDraft(constraintsOn, constraints),
        options,
      )
      setPhase({ action: run ? 'run' : 'create', state: 'success' })
      await new Promise((resolve) => setTimeout(resolve, SUCCESS_HOLD_MS))
      setProjectName('')
      setStart('')
      setEnd('')
      setScenarioID(null)
      setConstraintsOn(true)
      setConstraints(DEFAULT_PROJECT_CONSTRAINTS)
      setMaxRuns('')
      setRoundTimeout('')
      setMaxRunsError('')
      onOpenChange(false)
      onCreated?.()
      window.location.assign(`/p/${encodeURIComponent(created.id)}/?view=overview`)
    } catch (e) {
      setPhase(null)
      setError(e instanceof Error ? e.message : String(e))
    }
  }

  function phaseOf(action: 'run' | 'create'): SubmitPhase {
    return phase?.action === action ? phase.state : 'idle'
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-h-[90dvh] max-w-[calc(100%-2rem)] overflow-y-auto overscroll-contain sm:max-w-2xl" aria-busy={busy}>
        <DialogHeader>
          <DialogTitle>新建项目</DialogTitle>
          <DialogDescription>
            起点写授权范围与已知状态，终点写可判真假的目标；名称只作显示名。
          </DialogDescription>
        </DialogHeader>

        <Steps items={STEPS} current={step} onSelect={(next) => { if (!busy) setStep(next) }} />

        {/* One step at a time; the entry fade is the app's only page-level
            motion, so switching steps reads as the same surface changing. */}
        <div key={step} className="zrcin-view-enter space-y-4">
          {step === 0 && (
            <>
              <Field label="项目名称（必填）" error={showError('name') ? messageFor('name') : undefined}>
                <Input
                  ref={nameRef}
                  value={projectName}
                  onChange={(e) => setProjectName(e.target.value)}
                  onBlur={() => setTouched((current) => ({ ...current, name: true }))}
                  required
                  autoFocus
                  aria-label="项目名称"
                  aria-invalid={showError('name') || undefined}
                  data-user-invalid={showError('name') ? 'true' : undefined}
                  placeholder="例如：NX 门户外网评估"
                />
              </Field>
              <ChoiceCards
                label="场景"
                value={activeScenario?.id ?? ''}
                onChange={applyScenario}
                options={scenarioOptions}
              />
            </>
          )}

          {step === 1 && (
            <>
              <Field
                label="起点（必填）"
                hint="会原样交给commander与executor"
                error={showError('start') ? messageFor('start') : undefined}
              >
                <Textarea
                  ref={startRef}
                  rows={5}
                  value={start}
                  onChange={(e) => { setStart(e.target.value); setScenarioID(null) }}
                  onBlur={() => setTouched((current) => ({ ...current, start: true }))}
                  required
                  aria-label="起点"
                  aria-invalid={showError('start') || undefined}
                  data-user-invalid={showError('start') ? 'true' : undefined}
                  placeholder={
                    '例如：评估 example.com 的外网门户，起点是首页和登录口，已知一台测试账号；\n' +
                    '只在工作时间测试，不碰与门户无关的资产。'
                  }
                />
              </Field>
              <Field
                label="终点（必填）"
                hint="不会自动评分，由你（和commander）对照事实判断是否达成"
                error={showError('end') ? messageFor('end') : undefined}
              >
                <Textarea
                  ref={endRef}
                  rows={4}
                  value={end}
                  onChange={(e) => { setEnd(e.target.value); setScenarioID(null) }}
                  onBlur={() => setTouched((current) => ({ ...current, end: true }))}
                  required
                  aria-label="终点"
                  aria-invalid={showError('end') || undefined}
                  data-user-invalid={showError('end') ? 'true' : undefined}
                  placeholder="例如：证明外网门户存在未授权访问或可复现的高危漏洞，并为每条结论留下可复核的原始证据"
                />
              </Field>
            </>
          )}

          {step === 2 && (
            <>
              <div className="rounded-lg border border-hairline bg-surface-2/40">
                <div className="flex items-start gap-3 px-3 py-2.5">
                  <Switch
                    checked={constraintsOn}
                    onCheckedChange={toggleConstraints}
                    id="builtin-constraints"
                  />
                  <label
                    htmlFor="builtin-constraints"
                    className="min-w-0 flex-1 cursor-pointer text-caption leading-relaxed text-ink-2"
                  >
                    <span className="block font-medium text-ink">内置约束文档</span>
                    随项目进入派发与决策；可编辑或关闭。
                  </label>
                </div>
                {constraintsOn ? (
                  <div className="zrcin-view-enter border-t border-hairline p-3">
                    <Textarea
                      rows={10}
                      aria-label="内置约束文档"
                      className="font-mono text-caption"
                      value={constraints}
                      onChange={(e) => setConstraints(e.target.value)}
                    />
                    <div className="mt-2 flex flex-wrap items-center gap-2 text-meta text-ink-3">
                      <span className="zrcin-nums">
                        {constraintsEdited ? '已修改内置默认文本' : '内置默认文本'} · {constraints.trim().length} 字符
                      </span>
                      {constraintsEdited && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => setConstraints(DEFAULT_PROJECT_CONSTRAINTS)}
                        >
                          恢复内置默认
                        </Button>
                      )}
                    </div>
                  </div>
                ) : (
                  <div className="border-t border-hairline px-3 py-2 text-meta text-ink-3">
                    已取消：本次创建不发送约束文档（项目描述为空）。
                  </div>
                )}
              </div>

              {/* Options are applied before the first dispatch: without them the
                  first round runs under the instance defaults and the operator
                  has to pause, edit settings and resume to correct it. */}
              <div className="rounded-lg border border-hairline bg-surface-2/40">
                <div className="px-3 py-2.5 text-caption font-medium text-ink">项目选项</div>
                <div className="grid gap-3 border-t border-hairline px-3 py-2.5 sm:grid-cols-2">
                  <Field
                    label="executor并发"
                    hint={`留空跟随实例（${instanceMaxRuns ?? '…'}）；0 表示不限`}
                    error={maxRunsError || undefined}
                  >
                    <Input
                      value={maxRuns}
                      onChange={(e) => { setMaxRunsError(''); setMaxRuns(e.target.value) }}
                      aria-label="新项目的executor并发"
                      aria-invalid={Boolean(maxRunsError) || undefined}
                      type="number"
                      min={0}
                      step={1}
                      inputMode="numeric"
                      placeholder="跟随实例"
                    />
                  </Field>
                  <Field label="commander单轮时限" hint={`留空跟随实例（${durationLabel(instanceRoundTimeout)}）；0 表示不限`}>
                    <Input
                      value={roundTimeout}
                      onChange={(e) => setRoundTimeout(e.target.value)}
                      aria-label="新项目的commander单轮时限"
                      spellCheck={false}
                      autoCapitalize="none"
                      placeholder="例如 15m / 90s"
                    />
                  </Field>
                </div>
              </div>

              {error && (
                <div role="alert">
                  <Callout tone="destructive">{error}</Callout>
                </div>
              )}
            </>
          )}
        </div>

        <DialogFooter className="items-center gap-2">
          <Button variant="ghost" className="mr-auto" onClick={() => onOpenChange(false)} disabled={busy}>
            取消
          </Button>
          {step > 0 && (
            <Button variant="outline" onClick={() => setStep(step - 1)} disabled={busy}>
              上一步
            </Button>
          )}
          {step < 2 ? (
            <Button onClick={goNext} disabled={busy}>
              下一步
            </Button>
          ) : (
            <>
              <SubmitButton
                variant="outline"
                phase={phaseOf('create')}
                disabled={busy}
                idleLabel="只创建"
                loadingLabel="创建中…"
                successLabel="已创建"
                title="只建项目，保持尚未开始"
                onClick={() => void submit(false)}
              />
              <SubmitButton
                phase={phaseOf('run')}
                disabled={busy}
                idleLabel="创建并开始"
                loadingLabel="创建中…"
                successLabel="已开始"
                title="创建后让commander跑第一轮（需要已配置模型）"
                onClick={() => void submit(true)}
              />
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
