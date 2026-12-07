import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Check, ChevronDown, ChevronRight, Paperclip, TriangleAlert, X } from 'lucide-react'
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@cyber/ui'
import { api, ApiError } from '@/lib/api'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import { useSessionState } from '@/lib/session-state'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { Page } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { summarizeIntentFacts, type IntentFactRow, type IntentFactsSummary } from '@/lib/intent-detail'
import { shortAddress } from '@/lib/ioa'
import type { ConsoleAttachment, Event, Intent, Run } from '@/lib/types'
import { isImageAttachment } from './attachment.ts'
import {
  buildIntentGroups,
  buildFlow,
  buildObservation,
  buildProcess,
  consoleRounds,
  findIntent,
  findRun,
  groupGroups,
  GROUP_LABEL,
  GROUP_ORDER,
  hhmm,
  intentProvenanceLine,
  groupOfIntent,
  mergeFactsIntoFlow,
  runDuration,
  runForSession,
  stepIdea,
  TOOL_KINDS,
  toolCallSummary,
  type FlowItem,
  type GroupKey,
  type IntentGroup,
  type ObsTurn,
  type Process,
  type ProcessStep,
} from './model'
import { useRunEventsStream } from './stream'
import { SubagentsCard } from './SubagentsCard'

// ---------------------------------------------------------------------------
// ConsoleView — the runs panel as one conversation surface (docs/04 M2).
//
// Left column: the commander's assistant-mode session plus one group per
// intent. Right column: structure cards (意图说明 / 交接 / 结论) and the
// bubble flow of the selected session, with the run journal as the single
// source the bubbles render. Bottom: a fixed composer; only the commander
// session accepts input, and every send is one assistant round whose reply
// streams back through the same journal the flow renders.
// ---------------------------------------------------------------------------

type Selection = { kind: 'commander' } | { kind: 'exec'; runID: string }

export function ConsoleView({ participantID }: { participantID?: string }) {
  const runs = usePoll(api.runs, 5000)
  const intents = usePoll(api.intents, 5000)
  const location = useConsoleLocation()

  const [selected, setSelected] = useSessionState<Selection>('console.selection', { kind: 'commander' })
  // 窄容器（<@3xl）下会话列表是 disclosure：默认收起，点开看列表，选中即收。
  const [listOpen, setListOpen] = useState(false)
  const [adoptedFlash, setAdoptedFlash] = useState<string>('')
  const [roundEvents, setRoundEvents] = useState<Record<string, Event[]>>({})

  const allRuns = runs.data ?? []
  const allIntents = intents.data ?? []
  const groups = useMemo(() => buildIntentGroups(allIntents, allRuns), [allIntents, allRuns])
  const grouped = useMemo(() => groupGroups(groups), [groups])
  const rounds = useMemo(() => consoleRounds(allRuns), [allRuns])
  const drafts = useMemo(
    () => allIntents.filter((i) => i.status === 'draft').sort((a, b) => String(b.created_at).localeCompare(String(a.created_at))),
    [allIntents],
  )
  // 放弃是账本状态（dropped，docs/04 §3）：放弃过的草案落到左栏「已放弃」
  // 组，不再出现在待确认计数里，刷新也不会回来。
  const shownDrafts = drafts

  // ---- deep links: run / session / intent / participant → selection ----
  const params = new URLSearchParams(location.search)
  useEffect(() => {
    const runID = params.get('run')
    const sessionID = params.get('session')
    const intentID = params.get('intent')
    const participant = participantID ?? params.get('participant')
    if (runID) {
      if (findRun(allRuns, runID)) setSelected({ kind: 'exec', runID })
    } else if (sessionID) {
      const r = runForSession(allRuns, sessionID)
      if (r) setSelected({ kind: 'exec', runID: r.id })
    } else if (intentID) {
      const g = groups.find((x) => x.intent.id === intentID)
      if (g?.runs.length) setSelected({ kind: 'exec', runID: g.runs[0].id })
    } else if (participant) {
      // The IOA participant map is the only id space ?participant speaks; a
      // commander participant opens the assistant session, an intent
      // participant opens that intent's newest attempt.
      const isCommander = participant.startsWith('cmd') || participant.includes('commander')
      if (!isCommander) {
        const g = groups.find((x) => participant.includes(x.intent.id) || x.intent.id === participant)
        if (g?.runs.length) setSelected({ kind: 'exec', runID: g.runs[0].id })
        else setSelected({ kind: 'commander' })
      } else {
        setSelected({ kind: 'commander' })
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [params.toString(), runs.data, intents.data])

  const selectedRun = selected.kind === 'exec' ? findRun(allRuns, selected.runID) : undefined
  const selectedIntent =
    selected.kind === 'exec' && selectedRun?.intent_id ? findIntent(allIntents, selectedRun.intent_id) : undefined

  // ---- one active stream: the selected exec run, or the newest assistant round ----
  const newestRound = rounds[0]
  const activeStreamRunID = selected.kind === 'exec' ? selected.runID : newestRound?.id ?? null
  const { events: streamEvents, status: streamStatus } = useRunEventsStream(activeStreamRunID)

  // The commander round is detached (docs/04 M4): drafts and the settled run
  // row land in the ledger after the POST has answered. One reload when the
  // live stream closes brings both into the page.
  useEffect(() => {
    if (streamStatus === 'closed') {
      void runs.reload()
      void intents.reload()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [streamStatus])

  // Older assistant rounds replay through the polling endpoint once; only the
  // newest round owns the live stream.
  const olderRoundIDs = (selected.kind === 'commander' ? rounds.slice(1) : []).map((r) => r.id).join('|')
  useEffect(() => {
    if (!olderRoundIDs) {
      setRoundEvents({})
      return
    }
    let cancelled = false
    const ids = olderRoundIDs.split('|')
    Promise.all(ids.map((id) => api.events(id, 500, true).then((evts) => [id, evts] as const)))
      .then((list) => {
        if (!cancelled) setRoundEvents(Object.fromEntries(list))
      })
      .catch(() => {
        /* an unreadable old round renders as its later rounds only */
      })
    return () => {
      cancelled = true
    }
  }, [olderRoundIDs])

  const commanderEvents = useMemo(() => {
    const older = rounds
      .slice(1)
      .reverse()
      .flatMap((r) => roundEvents[r.id] ?? [])
    return [...older, ...streamEvents]
  }, [rounds, roundEvents, streamEvents])

  const execEvents = streamEvents

  // ---- conclusions: the selected intent's ledger facts (8s while selected) ----
  const selectedIntentID = selectedIntent?.id ?? ''
  useEffect(() => {
    setDescOpen(false)
  }, [selectedIntentID])
  const detail = usePoll(
    useCallback(
      () => (selectedIntentID ? api.intent(selectedIntentID) : Promise.resolve(null)),
      [selectedIntentID],
    ),
    8000,
  )
  const factsSummary = useMemo(() => {
    const d = detail.data
    if (!d) return null
    return summarizeIntentFacts(d.facts ?? [], { total: d.facts_total })
  }, [detail.data])

  // ---- composer ----
  const [text, setText] = useState('')
  const [attached, setAttached] = useState<ConsoleAttachment[]>([])
  // 图片附件的本地缩略预览：上传响应与所选文件同序，图片用本地的
  // objectURL 直接预览，不需要新的读回接口。发送或移除时释放。
  const [thumbs, setThumbs] = useState<Record<string, string>>({})
  const [sending, setSending] = useState(false)
  const [composerError, setComposerError] = useState('')
  const [sessionFilter, setSessionFilter] = useSessionState('console.search', '')
  // 执行会话右栏视图：过程（默认，人读的主线）/ 对话（气泡流）/ 观测（轮次
  // 轨迹投影）。选择在本页持久。
  const [execView, setExecView] = useSessionState<'process' | 'flow' | 'obs'>('console.execView', 'process')
  // 左栏分组折叠（指挥官入口除外，全部组可收可展），选择在本页持久。
  const [collapsedGroups, setCollapsedGroups] = useSessionState<Partial<Record<GroupKey, boolean>>>(
    'console.groupsCollapsed',
    {},
  )
  // 草案/已放弃意图没有可执行的 run：整卡点开右侧抽屉读建议全文与放弃记录。
  const [drawerIntentID, setDrawerIntentID] = useState<string | null>(null)
  const toggleGroup = (key: GroupKey) =>
    setCollapsedGroups((prev) => ({ ...prev, [key]: !prev[key] }))
  // The intent card stays one line by default: title and tags; the
  // description (often hundreds of characters) opens on demand so the
  // conversation keeps the first screen.
  const [descOpen, setDescOpen] = useState(false)
  // The @ button is an intent citation picker: the chosen @id lands at the
  // composer cursor, and the round input expands the cited intent's full text
  // (console.go), so the citation reaches the model instead of staying a
  // bare character the ledger digest cannot resolve.
  const [mentionOpen, setMentionOpen] = useState(false)
  const mentionPosRef = useRef<number | null>(null)
  const openMentions = (pos: number | null) => {
    mentionPosRef.current = pos
    setMentionOpen(true)
  }
  const pickMention = (id: string) => {
    const token = `@${id} `
    const at = mentionPosRef.current
    if (at === null || at > text.length) setText(text + token)
    else setText(text.slice(0, at) + token + text.slice(at))
    setMentionOpen(false)
  }
  const mentionIntents = useMemo(
    () => [...allIntents].sort((a, b) => String(b.created_at ?? '').localeCompare(String(a.created_at ?? ''))),
    [allIntents],
  )
  const fileInputRef = useRef<HTMLInputElement>(null)
  const scrollRef = useRef<HTMLDivElement>(null)
  const pinnedRef = useRef(true)
  const [showJump, setShowJump] = useState(false)

  const adoptDraft = async (id: string) => {
    try {
      await api.adoptIntent(id)
      setAdoptedFlash(id)
      await Promise.all([intents.reload(), runs.reload()])
    } catch (e) {
      setComposerError(e instanceof ApiError ? e.message : '采用失败')
    }
  }

  // 放弃落账本（dropped，docs/04 §3）：草案从待确认消失，出现在左栏「已放弃」
  // 组；没有本地隐藏状态，刷新不会让被拒的建议复活。
  const dropDraft = async (id: string) => {
    try {
      await api.dropIntent(id)
      await Promise.all([intents.reload(), runs.reload()])
    } catch (e) {
      setComposerError(e instanceof ApiError ? e.message : '放弃失败')
    }
  }

  const onScroll = () => {
    const el = scrollRef.current
    if (!el) return
    const near = el.scrollHeight - el.scrollTop - el.clientHeight < 80
    pinnedRef.current = near
    setShowJump(!near)
  }
  const scrollToLatest = () => {
    const el = scrollRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
    pinnedRef.current = true
    setShowJump(false)
  }
  // New content follows only while the operator is at the bottom; opening a
  // session always lands on the latest content (docs/04 §1.10).
  const flowLength = (selected.kind === 'exec' ? execEvents.length : commanderEvents.length) + drafts.length
  useEffect(() => {
    if (pinnedRef.current) scrollToLatest()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [flowLength, selected.kind, selected.kind === 'exec' ? selected.runID : 'commander'])
  useEffect(() => {
    requestAnimationFrame(scrollToLatest)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected.kind, selected.kind === 'exec' ? selected.runID : 'commander'])

  const uploadFiles = async (files: FileList | null) => {
    if (!files?.length) return
    setComposerError('')
    const picked = Array.from(files)
    try {
      const resp = await api.uploadAttachments(picked)
      const previews: Record<string, string> = {}
      picked.forEach((file, i) => {
        const saved = resp.files[i]
        if (saved && isImageAttachment(saved.mime)) previews[saved.path] = URL.createObjectURL(file)
      })
      if (Object.keys(previews).length > 0) setThumbs((prev) => ({ ...prev, ...previews }))
      setAttached((prev) => [...prev, ...resp.files])
    } catch (e) {
      setComposerError(e instanceof ApiError ? e.message : '上传失败')
    }
  }

  const send = async () => {
    const value = text.trim()
    if (!value || sending) return
    setSending(true)
    setComposerError('')
    try {
      await api.consoleMessage({
        text: value,
        attachments: attached.length ? attached : undefined,
        idempotency_key: crypto.randomUUID(),
      })
      setText('')
      setAttached([])
      setThumbs((prev) => {
        for (const url of Object.values(prev)) URL.revokeObjectURL(url)
        return {}
      })
      pinnedRef.current = true
      await runs.reload()
    } catch (e) {
      setComposerError(e instanceof ApiError ? e.message : '发送失败')
    } finally {
      setSending(false)
    }
  }

  // ---- left column ----
  // 列表里选中会话：窄容器下同时收起 disclosure；桌面无感。
  const selectSession = (next: Selection) => {
    setSelected(next)
    setListOpen(false)
  }
  function filterGroups(list: typeof groups) {
    const q = sessionFilter.trim().toLowerCase()
    if (!q) return list
    return list.filter(
      ({ intent, runs: rs }) =>
        intent.title.toLowerCase().includes(q) ||
        intent.id.toLowerCase().includes(q) ||
        rs.some((r) => r.id.toLowerCase().includes(q) || (r.session_id ?? '').toLowerCase().includes(q)),
    )
  }
  const sessionCount = groups.reduce((n, g) => n + g.runs.length, 0) + 1
  // 窄容器（<@3xl）展开时有限高度、自己滚动；≥@3xl 恢复桌面宽度与右分隔线。
  const sessionList = (
    <div className="flex h-[min(45vh,20rem)] min-h-0 w-full flex-col border-b border-hairline bg-surface-2 @3xl:h-full @3xl:border-b-0 @3xl:border-r">
      <div className="px-3 pb-2 pt-2.5">
        <input
          value={sessionFilter}
          onChange={(e) => setSessionFilter(e.target.value)}
          placeholder="搜索 run / 执行者 / 会话 / 意图标题"
          className="w-full rounded-md border border-[var(--input)] bg-card px-2.5 py-1.5 text-[12.5px] text-ink-1 outline-none focus:border-primary"
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3">
        <button
          onClick={() => selectSession({ kind: 'commander' })}
          className={`mb-1 w-full rounded-md px-2.5 py-2 text-left transition-colors ${
            selected.kind === 'commander' ? 'bg-surface-3 zrcin-selected' : 'hover:bg-surface-3'
          }`}
        >
          <div className="flex items-center gap-2">
            <span className="text-[13px] font-medium text-ink-1">指挥官</span>
            {shownDrafts.length > 0 && <span className="ml-auto h-1.5 w-1.5 rounded-full bg-primary" />}
          </div>
          {(shownDrafts.length > 0 || rounds.length > 0) && (
            <div className="mt-0.5 text-[11.5px] text-ink-3">
              {shownDrafts.length > 0 ? `意图建议 ${shownDrafts.length} 条待确认` : `最近回合 ${rounds[0].id}`}
            </div>
          )}
        </button>
        {GROUP_ORDER.map((key) => {
          // 放弃过的草案是 dropped 意图，走「已放弃」组，不进待确认。
          const list: IntentGroup[] = key === 'draft' ? shownDrafts.map((d) => ({ intent: d, runs: [] })) : grouped[key]
          if (!list.length) return null
          const visible = filterGroups(list)
          if (!visible.length) return null
          const collapsed = Boolean(collapsedGroups[key])
          return (
            <div key={key} className="mt-1">
              <button
                onClick={() => toggleGroup(key)}
                aria-expanded={!collapsed}
                className="flex w-full items-center gap-1 rounded-md px-1.5 pb-1 pt-2 text-left transition-colors hover:bg-surface-2"
              >
                {collapsed ? (
                  <ChevronRight className="size-3 flex-none text-ink-3" aria-hidden="true" />
                ) : (
                  <ChevronDown className="size-3 flex-none text-ink-3" aria-hidden="true" />
                )}
                <span className="zrcin-eyebrow">{GROUP_LABEL[key]}</span>
                <span className="zrcin-nums ml-auto text-[11px] text-ink-3">{visible.length}</span>
              </button>
              {!collapsed &&
                visible.map(({ intent, runs: intentRuns }) =>
                  // 草案与已放弃意图没有可执行的 run：整卡点开抽屉读建议全文。
                  intentRuns.length === 0 ? (
                    <button
                      key={intent.id}
                      onClick={() => setDrawerIntentID(intent.id)}
                      className="mb-1 w-full rounded-md border border-hairline bg-card px-2.5 py-1.5 text-left transition-colors hover:bg-surface-2"
                    >
                      <div className="flex items-center gap-1.5">
                        <StatusDot group={key} />
                        <span className="truncate text-[12.5px] font-medium text-ink-1">{intent.title}</span>
                      </div>
                    </button>
                  ) : (
                    <div key={intent.id} className="mb-1 rounded-md border border-hairline bg-card">
                      <div className="flex items-center gap-1.5 px-2.5 pb-0.5 pt-1.5">
                        <StatusDot group={key} />
                        <span className="truncate text-[12.5px] font-medium text-ink-1">{intent.title}</span>
                      </div>
                      {intentRuns.map((r) => (
                        <button
                          key={r.id}
                          onClick={() => selectSession({ kind: 'exec', runID: r.id })}
                          className={`w-full rounded-md px-2.5 py-1.5 text-left transition-colors ${
                            selected.kind === 'exec' && selected.runID === r.id
                              ? 'bg-surface-3 zrcin-selected'
                              : 'hover:bg-surface-2'
                          }`}
                        >
                          <div className="truncate text-[11.5px] text-ink-2">
                            {r.id} · {r.events ?? 0} 条
                          </div>
                          <div className="truncate text-[11px] text-ink-3">
                            {r.model || r.provider || r.node} · {runDuration(r)}
                          </div>
                        </button>
                      ))}
                    </div>
                  ),
                )}
            </div>
          )
        })}
      </div>
    </div>
  )

  // ---- right column pieces ----
  const events = selected.kind === 'exec' ? execEvents : commanderEvents
  // 单一时间线：journal 事件 + 意图已声明结论按时间交错（docs/04 §7）。
  const flow = useMemo(
    () => mergeFactsIntoFlow(buildFlow(events), selected.kind === 'exec' ? factsSummary?.rows ?? [] : []),
    [events, selected.kind, factsSummary],
  )

  const evtBar = (
    <EvtBar events={events} running={streamStatus === 'live'} runStatus={selectedRun?.status} />
  )

  // 观测面板：一次派生给出轮次轨迹与总览计数（docs/04 §7），只读。
  const observation = useMemo(
    () => (selected.kind === 'exec' ? buildObservation(events) : null),
    [events, selected.kind],
  )

  // 过程视图：结论先行、一轮=一步（docs/04 §7）。事实按声明时间锚进步骤。
  const process = useMemo(
    () => (selected.kind === 'exec' ? buildProcess(events, factsSummary?.rows ?? []) : null),
    [events, selected.kind, factsSummary],
  )

  const cards =
    selected.kind === 'exec' && selectedIntent ? (
      <section className="flex flex-col gap-2.5 px-5 pb-1 pt-3.5">
        <div className="overflow-hidden rounded-lg border border-hairline bg-card">
          {/* A disclosure needs something to open: without a description the
              card is a plain row — no chevron, no button. */}
          {selectedIntent.description ? (
            <>
              <button
                type="button"
                aria-expanded={descOpen}
                aria-controls="intent-desc"
                className="flex w-full flex-wrap items-center gap-x-2 gap-y-1 px-3.5 py-2 text-left text-ui text-ink-1 transition-colors hover:bg-surface-2/50"
                onClick={() => setDescOpen((v) => !v)}
              >
                {descOpen ? (
                  <ChevronDown className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
                ) : (
                  <ChevronRight className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
                )}
                <span className="min-w-0 truncate font-semibold">{selectedIntent.title}</span>
                <span className="ml-auto flex flex-none flex-wrap gap-1.5">
                  <Chip>{selectedIntent.status === 'draft' ? '来源：助手建议（待确认）' : `来源：${selectedIntent.created_by_participant_id ?? '操作员'}`}</Chip>
                  {selectedIntent.eval && <Chip>验收：{selectedIntent.eval}</Chip>}
                </span>
              </button>
              <div id="intent-desc" hidden={!descOpen}>
                {descOpen && (
                  <div className="border-t border-hairline px-3.5 py-2 text-caption text-ink-2">
                    <MiniMarkdown text={selectedIntent.description} />
                  </div>
                )}
              </div>
            </>
          ) : (
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 px-3.5 py-2 text-ui text-ink-1">
              <span className="min-w-0 truncate font-semibold">{selectedIntent.title}</span>
              <span className="ml-auto flex flex-none flex-wrap gap-1.5">
                <Chip>{selectedIntent.status === 'draft' ? '来源：助手建议（待确认）' : `来源：${selectedIntent.created_by_participant_id ?? '操作员'}`}</Chip>
                {selectedIntent.eval && <Chip>验收：{selectedIntent.eval}</Chip>}
              </span>
            </div>
          )}
        </div>
        {selectedRun && <SubagentsCard run={selectedRun} />}
      </section>
    ) : null

  const assistantCard =
    selected.kind === 'commander' ? (
      <section className="px-5 pb-1 pt-3.5">
        <div className="text-[12px] text-ink-3">
          每回合携带：项目三份文档原文、账本摘要（意图 {allIntents.length} 条，草案 {shownDrafts.length} 条待确认）、@ 引用的意图全文。
        </div>
      </section>
    ) : null

  const headerMeta =
    selected.kind === 'exec' && selectedRun
      ? `${selectedRun.id} · ${selectedRun.model || selectedRun.provider || selectedRun.node} · ${runDuration(selectedRun)} · ${events.length} 条事件`
      : newestRound
        ? `最新回合 ${newestRound.id} · ${rounds.length} 回合`
        : '尚无回合'

  return (
    <Page title="运行" scroll={false} className="@container">
      <div className="flex h-full min-h-0 flex-col @3xl:flex-row">
        <WorkspaceSidebar label="会话" summary={`${sessionCount} 条`} expanded={listOpen} onToggle={() => setListOpen((v) => !v)} className="@3xl:w-[clamp(240px,26%,300px)]">
          {sessionList}
        </WorkspaceSidebar>
        <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
          <div className="flex min-h-[44px] flex-none items-center gap-2.5 border-b border-hairline bg-card px-5 py-2.5">
            <h1 className="truncate text-[15px] font-semibold text-ink-1">
              {selected.kind === 'exec' ? selectedIntent?.title ?? selectedRun?.id ?? '执行会话' : '指挥官'}
            </h1>
            {selected.kind === 'exec' && selectedRun && (
              <span
                className={`rounded-full px-2.5 py-0.5 text-[11px] font-semibold ${
                  selectedRun.status === 'running' ? 'bg-success/10 text-success' : 'bg-surface-3 text-ink-2'
                }`}
              >
                {selectedRun.status === 'running' ? '运行中' : selectedRun.status ?? ''}
              </span>
            )}
            <span className="truncate text-[11.5px] text-ink-3">{headerMeta}</span>
            {selected.kind === 'exec' && (
              <div className="flex flex-none overflow-hidden rounded-md border border-[var(--border)] text-[11.5px]">
                {([['process', '过程'], ['flow', '对话'], ['obs', '观测']] as const).map(([v, label]) => (
                  <button
                    key={v}
                    onClick={() => setExecView(v)}
                    className={`px-2.5 py-0.5 transition-colors ${
                      execView === v ? 'bg-surface-3 font-semibold text-ink-1' : 'text-ink-3 hover:text-ink-1'
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            )}
            {streamStatus === 'live' && <span className="ml-auto whitespace-nowrap text-[11px] text-success">● SSE 已连接</span>}
            {streamStatus === 'closed' && <span className="ml-auto whitespace-nowrap text-[11px] text-ink-3">● 已结束</span>}
            {streamStatus === 'error' && <span className="ml-auto whitespace-nowrap text-[11px] text-destructive">● 流中断</span>}
          </div>

        <div ref={scrollRef} onScroll={onScroll} className="min-h-0 flex-1 overflow-y-auto">
          {assistantCard}
          {cards}
          {(selected.kind === 'commander' || execView === 'flow') && (
            <FlowView
              items={flow}
              empty={events.length === 0}
              commander={selected.kind === 'commander'}
              onEditLast={(t) => {
                setText(t)
                setComposerError('')
              }}
            />
          )}
          {selected.kind === 'exec' && execView === 'process' && process && (
            <ProcessView process={process} run={selectedRun} facts={factsSummary} />
          )}
          {selected.kind === 'exec' && execView === 'obs' && observation && (
            <ObservationView obs={observation} run={selectedRun} facts={factsSummary} />
          )}
          {selected.kind === 'commander' && (
            <div className="px-5 pb-2">
              {shownDrafts
                .map((d) => (
                  <DraftCard
                    key={d.id}
                    intent={d}
                    adopted={adoptedFlash === d.id}
                    onAdopt={() => adoptDraft(d.id)}
                    onRewrite={() => {
                      setText(`${d.title}\n${d.description ?? ''}`.trim())
                    }}
                    onDrop={() => void dropDraft(d.id)}
                  />
                ))}
              {adoptedFlash && <div className="mt-1 text-center text-[11.5px] text-success">已确认下发</div>}
            </div>
          )}
          {selected.kind === 'exec' && execView === 'flow' && <div className="px-5 pb-4">{evtBar}</div>}
        </div>

        {showJump && (
          <button
            onClick={scrollToLatest}
            className="absolute bottom-3 right-6 z-10 rounded-full border border-[var(--border)] bg-card px-3.5 py-1 text-[12px] font-semibold text-ink-2 shadow-lg hover:border-primary hover:text-ink-1"
          >
            ↓ 回到最新
          </button>
        )}

        <Composer
          enabled={selected.kind === 'commander'}
          text={text}
          onText={setText}
          attached={attached}
          thumbs={thumbs}
          onRemoveAttachment={(i) => {
            const removed = attached[i]
            if (removed) {
              const url = thumbs[removed.path]
              if (url) URL.revokeObjectURL(url)
              setThumbs((prev) => {
                if (!url) return prev
                const next = { ...prev }
                delete next[removed.path]
                return next
              })
            }
            setAttached((prev) => prev.filter((_, idx) => idx !== i))
          }}
          onPickFiles={() => fileInputRef.current?.click()}
          onSend={send}
          sending={sending}
          error={composerError}
          mentionOpen={mentionOpen}
          mentionIntents={mentionIntents}
          onOpenMentions={openMentions}
          onPickMention={pickMention}
          onCloseMentions={() => setMentionOpen(false)}
        />
        <input
          ref={fileInputRef}
          type="file"
          multiple
          className="hidden"
          onChange={(e) => {
            void uploadFiles(e.target.files)
            e.target.value = ''
          }}
        />
        <IntentDrawer
          intent={drawerIntentID ? findIntent(allIntents, drawerIntentID) : undefined}
          onClose={() => setDrawerIntentID(null)}
        />
        </div>
      </div>
    </Page>
  )
}

// ---------------------------------------------------------------------------
// Pieces
// ---------------------------------------------------------------------------

function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="rounded-full border border-hairline bg-surface-2 px-2 py-px text-[11px] text-ink-2">{children}</span>
  )
}

// 草案/已放弃意图的抽屉：左栏没有可执行 run 的卡片点开这里，读建议全文与
// 放弃/采用记录。内容全部来自账本的 intent 行，不新增解释。
function IntentDrawer({ intent, onClose }: { intent: Intent | undefined; onClose: () => void }) {
  const provenance = intent ? intentProvenanceLine(intent) : ''
  return (
    <Sheet open={Boolean(intent)} onOpenChange={(open) => !open && onClose()}>
      <SheetContent side="right" closeLabel="关闭" className="flex flex-col gap-3 overflow-y-auto sm:max-w-md">
        <SheetHeader>
          <SheetTitle>{intent?.title ?? ''}</SheetTitle>
          <SheetDescription className="font-mono text-[11px]">{intent?.id ?? ''}</SheetDescription>
        </SheetHeader>
        {intent && (
          <>
            <div className="flex flex-wrap gap-1.5">
              <Chip>{GROUP_LABEL[groupOfIntent(intent)]}</Chip>
              {provenance && <Chip>{provenance}</Chip>}
              {intent.eval && <Chip>验收：{intent.eval}</Chip>}
            </div>
            {intent.description && <MiniMarkdown text={intent.description} />}
            <div className="mt-auto text-[11px] text-ink-3">创建于 {new Date(intent.created_at).toLocaleString()}</div>
          </>
        )}
      </SheetContent>
    </Sheet>
  )
}

function StatusDot({ group }: { group: GroupKey }) {
  const cls: Record<GroupKey, string> = {
    running: 'bg-success motion-safe:animate-pulse',
    waiting: 'bg-warning',
    pending: 'bg-ink-3 opacity-50',
    draft: 'bg-ai',
    dropped: 'bg-ink-3 opacity-50',
    stopped: 'bg-stopped',
    done: 'bg-success',
    parked: 'bg-warning',
  }
  return <span className={`h-2 w-2 flex-none rounded-full ${cls[group]}`} />
}

function FlowView({
  items,
  empty,
  commander,
  onEditLast,
}: {
  items: FlowItem[]
  empty: boolean
  commander: boolean
  onEditLast: (text: string) => void
}) {
  const lastUserIndex = (() => {
    for (let i = items.length - 1; i >= 0; i--) if (items[i].type === 'user') return i
    return -1
  })()
  if (empty) {
    return (
      <div className="px-5 py-10 text-center">
        <div className="mx-auto flex max-w-md items-center justify-center gap-2.5 text-[11.5px] text-ink-3">
          <span className="h-px w-14 bg-hairline" />
          {commander ? '还没有对话' : '该会话还没有事件'}
          <span className="h-px w-14 bg-hairline" />
        </div>
      </div>
    )
  }
  return (
    <div className="flex flex-col gap-1.5 px-5 pb-2 pt-2">
      {items.map((item, i) => {
        if (item.type === 'user') {
          const text = item.text
          return (
            <div key={i} className="group flex flex-row-reverse items-start gap-2.5">
              <Avatar tone="op">操</Avatar>
              <div className="flex min-w-0 max-w-[min(72ch,78%)] flex-col items-end gap-1">
                <div className="rounded-[10px] rounded-br-sm bg-info/10 px-3.5 py-2 text-[13.5px] text-ink-1">
                  <MiniMarkdown text={text} />
                </div>
                <div className="flex gap-1.5 opacity-0 transition-opacity group-hover:opacity-100">
                  <button
                    className="rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-px text-[11px] text-ink-2 hover:border-primary hover:text-ink-1"
                    onClick={() => void navigator.clipboard?.writeText(text)}
                  >
                    复制
                  </button>
                  {commander && i === lastUserIndex && (
                    <button
                      className="rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-px text-[11px] text-ink-2 hover:border-primary hover:text-ink-1"
                      title="取回输入框修改后重新发送"
                      onClick={() => onEditLast(text)}
                    >
                      编辑
                    </button>
                  )}
                </div>
              </div>
            </div>
          )
        }
        if (item.type === 'assistant') {
          return (
            <div key={i} className="flex items-start gap-2.5">
              <Avatar tone="exec">执</Avatar>
              <div className="min-w-0 max-w-[min(72ch,78%)] flex-col">
                <div className="rounded-[10px] rounded-bl-sm border border-[var(--border)] bg-card px-3.5 py-2 text-[13.5px] text-ink-1">
                  <MiniMarkdown text={item.text || '…'} />
                  {item.streaming && <span className="ml-0.5 inline-block h-[1.05em] w-[7px] motion-safe:animate-pulse bg-current align-text-bottom" />}
                </div>
              </div>
            </div>
          )
        }
        if (item.type === 'peer') {
          return (
            <div key={i} className="flex items-start gap-2.5">
              <div className="mt-0.5 flex h-7 w-7 flex-none items-center justify-center rounded-full border border-ai/25 bg-ai/12 text-[8.5px] font-bold tracking-wide text-ai">
                IOA
              </div>
              <div className="min-w-0 max-w-[min(72ch,78%)]">
                <div className="rounded-[10px] rounded-bl-sm border border-dashed border-ai/25 bg-surface-2 px-3.5 py-2 text-[13px] text-ink-1">
                  <div className="mb-1 flex flex-wrap items-center gap-1.5 text-[11px] text-ink-3">
                    <span className="rounded-full bg-ai/10 px-2 py-px font-bold text-ai">同伴</span>
                    <span title={item.sender}>节点 {shortAddress(item.sender)}</span>
                    {item.time && <span>· {item.time}</span>}
                    {item.messageId && <span title={item.messageId}>· {item.messageId.slice(0, 8)}</span>}
                  </div>
                  <MiniMarkdown text={item.body || '（空通知）'} />
                </div>
              </div>
            </div>
          )
        }
        if (item.type === 'handoff') {
          // 交接内联：发生在哪两步之间一目了然（同伴消息 / 平台注入）。
          return (
            <div key={i} className="ml-9 flex gap-2 rounded-md border border-dashed border-ai/25 bg-surface-2 px-2.5 py-1.5">
              <span className="h-fit flex-none whitespace-nowrap rounded-full bg-info/10 px-2 py-px text-[11px] font-semibold text-info">
                {item.channel === 'peer' ? '同伴' : '注入'}
              </span>
              <p className="min-w-0 text-[12.5px] leading-relaxed text-ink-2">
                <MiniMarkdown text={item.text || '（空交接）'} />
              </p>
            </div>
          )
        }
        if (item.type === 'fact') {
          const row = item.row
          return (
            <div
              key={`fact-${row.id}-${i}`}
              className={`ml-9 flex items-center gap-2 rounded-md bg-success/[0.06] px-2.5 py-1 ${row.withdrawn ? 'opacity-55' : ''}`}
            >
              <span className={`flex-none ${row.withdrawn ? 'text-ink-3' : 'text-success'}`}>●</span>
              <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium text-ink-1">{row.title}</span>
              {row.withdrawn && <span className="flex-none text-[11px] italic text-ink-3">已撤回</span>}
              <span className="flex-none text-[11px] text-success">{row.evidence} 条证据</span>
            </div>
          )
        }
        if (item.type === 'tool') {
          return <ToolBlock key={i} call={item.call} result={item.result} />
        }
        return (
          <div key={i} className="my-1.5 flex items-center justify-center gap-2.5 text-[11.5px] text-ink-3">
            <span className="h-px w-14 bg-hairline" />
            <span className={item.tone === 'error' ? 'text-destructive' : item.tone === 'warn' ? 'text-warning' : ''}>
              {item.text}
              {item.at ? ` · ${hhmm(item.at)}` : ''}
            </span>
            <span className="h-px w-14 bg-hairline" />
          </div>
        )
      })}
    </div>
  )
}

function Avatar({ tone, children }: { tone: 'op' | 'exec' | 'cmd'; children: ReactNode }) {
  const cls = tone === 'op' ? 'bg-primary' : tone === 'cmd' ? 'bg-ai' : 'bg-success'
  return (
    <div className={`mt-0.5 flex h-7 w-7 flex-none items-center justify-center rounded-full text-[12px] font-bold text-white ${cls}`}>
      {children}
    </div>
  )
}

function ToolBlock({ call, result }: { call: Event; result?: Event }) {
  const [open, setOpen] = useState(false)
  const tool = call.tool ?? result?.tool ?? 'tool'
  const dur = result?.duration_ms ? `${(result.duration_ms / 1000).toFixed(1)}s` : '—'
  const ok = result ? result.ok !== false : undefined
  const cmdFirst = toolCallSummary(call)
  return (
    <div className={`mt-1.5 overflow-hidden rounded-lg border text-[12.5px] ${ok === false ? 'border-destructive/50' : 'border-[var(--border)]'} bg-surface-2`}>
      <button className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left font-mono text-[12px]" onClick={() => setOpen((v) => !v)}>
        <span className="text-[11px] text-ink-3">{open ? '▾' : '▸'}</span>
        <span className="font-bold text-ink-1">{tool}</span>
        <span className="text-ink-3">{dur}</span>
        <span className={ok === false ? 'text-destructive' : 'text-success'}>
          {ok === undefined ? '·' : ok ? <Check className="size-3" aria-hidden="true" /> : <X className="size-3" aria-hidden="true" />}
        </span>
        {cmdFirst && <span className="min-w-0 flex-1 truncate text-ink-2">{cmdFirst}</span>}
      </button>
      {open && (
        <div className="border-t border-hairline">
          {call.text && (
            <>
              <div className="px-2.5 pt-1.5 text-[11px] font-bold tracking-wider text-ink-3">输入</div>
              <pre className="overflow-x-auto px-2.5 py-1.5 font-mono text-[11.5px] leading-relaxed text-ink-2">{call.text}</pre>
            </>
          )}
          {result?.text && (
            <>
              <div className="border-t border-dashed border-hairline px-2.5 pt-1.5 text-[11px] font-bold tracking-wider text-ink-3">输出</div>
              <pre className="max-h-64 overflow-auto px-2.5 py-1.5 font-mono text-[11.5px] leading-relaxed text-ink-2">{result.text}</pre>
            </>
          )}
        </div>
      )}
    </div>
  )
}

function DraftCard({
  intent,
  adopted,
  onAdopt,
  onRewrite,
  onDrop,
}: {
  intent: Intent
  adopted: boolean
  onAdopt: () => void
  onRewrite: () => void
  onDrop: () => void
}) {
  return (
    <div className={`mt-2 max-w-[min(72ch,86%)] overflow-hidden rounded-[10px] border ${adopted ? 'border-success' : 'border-ai'} bg-card`}>
      <div className={`flex items-center gap-2 px-3 py-1.5 text-[11.5px] ${adopted ? 'bg-success/10' : 'bg-ai/10'}`}>
        <span className={`font-bold tracking-wide ${adopted ? 'text-success' : 'text-ai'}`}>
          {adopted ? '意图建议 · 已确认下发' : '意图建议 · 待确认'}
        </span>
        <span className="ml-auto font-mono text-[11px] text-ink-3">{intent.id}</span>
      </div>
      <div className="px-3 pb-1.5 pt-2.5">
        <div className="text-[13.5px] font-semibold text-ink-1">{intent.title}</div>
        {intent.description && (
          <div className="mt-1 text-[12.5px] text-ink-2">
            <MiniMarkdown text={intent.description} />
          </div>
        )}
      </div>
      {adopted ? (
        <div className="px-3 pb-2.5 text-[12px] text-success">✓ 已入待派发队列，等待执行者认领{intent.adopted_by ? ` · ${intent.adopted_by}` : ''}</div>
      ) : (
        <div className="flex flex-wrap items-center gap-2 px-3 pb-2.5 pt-1">
          <button className="rounded-md bg-primary-solid px-3.5 py-1 text-[12px] font-semibold text-primary-foreground hover:opacity-90" onClick={onAdopt}>
            确认下发
          </button>
          <button className="rounded-md border border-[var(--border)] bg-surface-2 px-3 py-1 text-[12px] font-semibold text-ink-1" onClick={onRewrite}>
            改写
          </button>
          <button className="rounded-md border border-[var(--border)] bg-surface-2 px-3 py-1 text-[12px] font-semibold text-ink-1" onClick={onDrop}>
            放弃
          </button>
        </div>
      )}
    </div>
  )
}

function EvtBar({ events, running, runStatus }: { events: Event[]; running: boolean; runStatus?: string }) {
  const [open, setOpen] = useState(false)
  const tools = events.filter((e) => TOOL_KINDS.has(e.kind)).length
  const failed = events.filter((e) => e.kind === 'tool_result' && e.ok === false).length
  // The run row's own status wins: a replaying settled run must not read as
  // 运行中 just because its stream is still open.
  const summary = runStatus
    ? {
        failed: { label: '失败', cls: 'text-destructive' },
        canceled: { label: '已取消', cls: 'text-destructive' },
        done: { label: failed > 0 ? `${failed} 次失败` : '成功', cls: failed > 0 ? 'text-destructive' : 'text-success' },
        running: { label: failed > 0 ? `${failed} 次失败` : '运行中', cls: failed > 0 ? 'text-destructive' : 'text-success' },
      }[runStatus] ?? { label: runStatus, cls: 'text-ink-2' }
    : { label: failed > 0 ? `${failed} 次失败` : running ? '运行中' : '成功', cls: failed > 0 ? 'text-destructive' : 'text-success' }
  return (
    <div className="overflow-hidden rounded-lg border border-[var(--border)] bg-card">
      <button className="flex w-full flex-wrap items-center gap-2.5 px-3.5 py-2 text-left text-[12.5px] text-ink-2" onClick={() => setOpen((v) => !v)}>
        <span className="text-[11px] text-ink-3">{open ? '▾' : '▸'}</span>
        <b className="text-[12.5px] text-ink-1">事件流</b>
        <span>{events.length} 条事件 · 工具 {tools} 次</span>
        <span className={`font-semibold text-[12px] ${summary.cls}`}>{summary.label}</span>
      </button>
      {open && (
        <div className="border-t border-hairline px-3.5 py-2">
          {events.map((e, i) => {
            const inline = TOOL_KINDS.has(e.kind)
            return (
              <div key={e.event_id ?? i} className={`flex items-center gap-2 rounded-md px-2 py-0.5 font-mono text-[11.5px] text-ink-2 hover:bg-surface-2 ${inline ? 'opacity-45' : ''}`}>
                <span className="w-36 flex-none text-ink-3">
                  {e.kind}
                  {inline ? ' ·已内联' : ''}
                </span>
                <span className="min-w-0 flex-1 truncate">{(e.text ?? e.tool ?? '').slice(0, 120)}</span>
                <span className="flex-none text-ink-3">{hhmm(e.at)}</span>
              </div>
            )
          })}
          {!events.length && <div className="py-1 text-[11.5px] text-ink-3">暂无事件</div>}
        </div>
      )}
    </div>
  )
}

function ProcessView({
  process,
  run,
  facts,
}: {
  process: Process
  run?: Run
  facts: IntentFactsSummary | null
}) {
  const steps = process.steps
  if (!steps.length && !facts?.rows.length) {
    return (
      <div className="px-5 py-10 text-center text-[11.5px] text-ink-3">
        <span className="mx-2.5 inline-flex items-center gap-2.5 align-middle">
          <span className="h-px w-14 bg-hairline" />
          该会话还没有执行记录
          <span className="h-px w-14 bg-hairline" />
        </span>
      </div>
    )
  }
  const failures = steps.reduce((n, s) => n + s.tools.filter((t) => t.result?.ok === false).length, 0)
  const tools = steps.reduce((n, s) => n + s.tools.length, 0)
  const numbered = steps.filter((s) => s.id !== '')
  const summaryFacts = process.summaryFacts
  return (
    <div className="flex flex-col gap-2.5 px-5 pb-4 pt-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-hairline bg-card px-3.5 py-2 text-[12px] text-ink-2">
        <b className="text-[12.5px] text-ink-1">过程</b>
        {run?.status === 'failed' || run?.status === 'canceled' ? (
          <span className="font-semibold text-destructive">{run.status === 'failed' ? '失败' : '已取消'}</span>
        ) : run ? (
          <span className={`font-semibold ${failures > 0 ? 'text-destructive' : 'text-success'}`}>
            {failures > 0 ? `${failures} 次失败` : run.status === 'running' ? '进行中' : '已完成'}
          </span>
        ) : null}
        <span>{numbered.length} 步</span>
        <span>
          工具 {tools} 次{failures > 0 ? ` · 失败 ${failures}` : ''}
        </span>
        <span>
          结论 {facts ? `${facts.active}/${facts.total}` : '—'} · 证据 {facts?.evidence ?? 0} 条
        </span>
        {summaryFacts.length > 0 && <span>前提/未锚定 {summaryFacts.length} 条</span>}
      </div>
      {summaryFacts.length > 0 && <ProcessSummaryCard rows={summaryFacts} />}
      {steps.map((step) =>
        step.id === '' ? <PreludeCard key={`pre-${step.at ?? '0'}`} step={step} /> : null,
      )}
      {numbered.map((step, i) => (
        <StepCard key={`${step.id}-${i}`} step={step} index={i + 1} />
      ))}
    </div>
  )
}

function ProcessSummaryCard({ rows }: { rows: IntentFactRow[] }) {
  const [open, setOpen] = useState(true)
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <button
        className="flex w-full items-center gap-2 border-b border-hairline px-3 py-1.5 text-[11.5px] text-ink-3"
        onClick={() => setOpen((v) => !v)}
      >
        <span className="text-[11px] text-ink-3">{open ? '▾' : '▸'}</span>
        <span className="font-semibold text-ink-1">前提与未锚定记录</span>
        <span>{rows.length} 条 · 执行前已成立或无法归属到具体步骤</span>
      </button>
      {open && (
        <div className="flex flex-col gap-1 px-3 py-2">
          {rows.map((row) => (
            <div key={row.id} className={`flex items-center gap-2 text-[12px] ${row.withdrawn ? 'opacity-55' : ''}`}>
              <span className={`flex-none ${row.withdrawn ? 'text-ink-3' : 'text-success'}`}>●</span>
              <span className="min-w-0 flex-1 truncate text-ink-1">{row.title}</span>
              {row.role === 'premise' && <Chip>前提</Chip>}
              {row.withdrawn && <span className="flex-none text-[11px] italic text-ink-3">已撤回</span>}
              <span className="flex-none text-[11px] text-ink-3">{row.evidence} 证据</span>
            </div>
          ))}
        </div>
      )}
    </div>
  )
}

function PreludeCard({ step }: { step: ProcessStep }) {
  const empty = !step.handoffs.length && !step.narrative && !step.tools.length && !step.artifacts.length && !step.problems.length
  if (empty) return null
  return (
    <div className="overflow-hidden rounded-lg border border-dashed border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3 py-1.5 text-[11.5px] text-ink-3">
        <span className="font-semibold text-ink-1">开场</span>
        <span>执行开始前注入的简报与交接</span>
      </div>
      <div className="flex flex-col gap-1.5 px-3 py-2">
        {step.handoffs.map((h, i) => (
          <div key={`ho-${i}`} className="flex gap-2 rounded-md border border-dashed border-ai/25 bg-surface-2 px-2.5 py-1.5">
            <span className="h-fit flex-none whitespace-nowrap rounded-full bg-info/10 px-2 py-px text-[11px] font-semibold text-info">
              {h.channel === 'peer' ? '同伴' : '注入'}
            </span>
            <p className="min-w-0 text-[12.5px] leading-relaxed text-ink-2">
              <MiniMarkdown text={h.text || '（空交接）'} />
            </p>
          </div>
        ))}
        {step.artifacts.map((a, i) => (
          <div key={`ar-${i}`} className="text-[11.5px] text-ink-2">
            产出{a.tool ? ` · ${a.tool}` : ''}
            {a.text ? ` · ${a.text.slice(0, 120)}` : ''}
          </div>
        ))}
        {step.problems.map((p, i) => (
          <div key={`pb-${i}`} className={`text-[11.5px] ${p.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
            {p.tone === 'error' ? <X className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" /> : <TriangleAlert className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" />}
            {p.text}
          </div>
        ))}
        {step.tools.map((t, i) => (
          <ToolBlock key={`tl-${i}`} call={t.call} result={t.result} />
        ))}
      </div>
    </div>
  )
}

function StepCard({ step, index }: { step: ProcessStep; index: number }) {
  const [narrativeOpen, setNarrativeOpen] = useState(false)
  const failures = step.tools.filter((t) => t.result?.ok === false).length
  const hasNarrative = Boolean(step.narrative || step.conclusion)
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3 py-1.5 text-[11.5px] text-ink-3">
        <span className="font-semibold text-ink-1">第 {index} 步</span>
        {step.at && (
          <span>
            {hhmm(step.at)}
            {step.endedAt ? `–${hhmm(step.endedAt)}` : ''}
          </span>
        )}
        {step.tools.length > 0 &&
          (failures > 0 ? (
            <span className="font-semibold text-destructive">· {failures} 次失败</span>
          ) : (
            <span className="text-success">· {step.tools.length} 次调用</span>
          ))}
        {step.stopReason && <span>· 结束：{step.stopReason}</span>}
      </div>
      <div className="flex flex-col gap-1.5 px-3 py-2">
        {(() => {
          const idea = stepIdea(step.narrative)
          if (!idea && !hasNarrative) return null
          return (
            <div className="text-[12.5px] leading-relaxed text-ink-1">
              <span className="mr-1.5 whitespace-nowrap rounded-full bg-surface-3 px-2 py-px text-[11px] text-ink-3">想法</span>
              {idea || '（无文字叙述）'}
              {hasNarrative && (
                <button
                  className="ml-1.5 whitespace-nowrap text-[11px] font-semibold text-info hover:underline"
                  onClick={() => setNarrativeOpen((v) => !v)}
                >
                  {narrativeOpen ? '收起叙述' : '展开完整叙述'}
                </button>
              )}
            </div>
          )
        })()}
        {narrativeOpen && hasNarrative && (
          <div className="rounded-md bg-surface-2 px-2.5 py-1.5 text-[12.5px] leading-relaxed text-ink-2">
            {step.narrative && <MiniMarkdown text={step.narrative} />}
            {step.conclusion && step.conclusion !== step.narrative && (
              <>
                <div className="mt-1.5 mb-0.5 text-[11px] font-bold tracking-wider text-ink-3">收尾</div>
                <MiniMarkdown text={step.conclusion} />
              </>
            )}
          </div>
        )}
        {step.handoffs.map((h, i) => (
          <div key={`ho-${i}`} className="flex gap-2 rounded-md border border-dashed border-ai/25 bg-surface-2 px-2.5 py-1.5">
            <span className="h-fit flex-none whitespace-nowrap rounded-full bg-info/10 px-2 py-px text-[11px] font-semibold text-info">
              {h.channel === 'peer' ? '同伴' : '注入'}
            </span>
            <p className="min-w-0 text-[12.5px] leading-relaxed text-ink-2">
              <MiniMarkdown text={h.text || '（空交接）'} />
            </p>
          </div>
        ))}
        {step.artifacts.map((a, i) => (
          <div key={`ar-${i}`} className="text-[11.5px] text-ink-2">
            产出{a.tool ? ` · ${a.tool}` : ''}
            {a.at ? ` · ${hhmm(a.at)}` : ''}
            {a.text ? ` · ${a.text.slice(0, 120)}` : ''}
          </div>
        ))}
        {step.tools.map((t, i) => (
          <ToolBlock key={`tl-${i}`} call={t.call} result={t.result} />
        ))}
        {step.problems.map((p, i) => (
          <div key={`pb-${i}`} className={`text-[11.5px] ${p.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
            {p.tone === 'error' ? <X className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" /> : <TriangleAlert className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" />}
            {p.text}
            {p.at ? ` · ${hhmm(p.at)}` : ''}
          </div>
        ))}
        {step.facts.map((f) => (
          <div key={f.id} className={`flex items-center gap-2 rounded-md bg-success/[0.06] px-2.5 py-1 ${f.withdrawn ? 'opacity-55' : ''}`}>
            <span className={`flex-none ${f.withdrawn ? 'text-ink-3' : 'text-success'}`}>✔</span>
            <span className="min-w-0 flex-1 truncate text-[12.5px] font-medium text-ink-1">{f.title}</span>
            {f.withdrawn && <span className="flex-none text-[11px] italic text-ink-3">已撤回</span>}
            <span className="flex-none text-[11px] text-success">{f.evidence} 条证据</span>
          </div>
        ))}
      </div>
    </div>
  )
}

function ObservationView({
  obs,
  run,
  facts,
}: {
  obs: ReturnType<typeof buildObservation>
  run?: Run
  facts: IntentFactsSummary | null
}) {
  const failures = obs.totals.toolFailures
  const statusCopy =
    run?.status === 'failed' || run?.status === 'canceled'
      ? { label: run.status === 'failed' ? '失败' : '已取消', cls: 'text-destructive' }
      : run
        ? { label: failures > 0 ? `${failures} 次失败` : run.status === 'running' ? '运行中' : '成功', cls: failures > 0 ? 'text-destructive' : 'text-success' }
        : null
  return (
    <div className="flex flex-col gap-2.5 px-5 pb-4 pt-3">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-hairline bg-card px-3.5 py-2 text-[12px] text-ink-2">
        <b className="text-[12.5px] text-ink-1">观测</b>
        {statusCopy && <span className={`font-semibold ${statusCopy.cls}`}>{statusCopy.label}</span>}
        <span>轮次 {obs.totals.turns}</span>
        <span>
          工具 {obs.totals.tools} 次{failures > 0 ? ` · 失败 ${failures}` : ''}
        </span>
        <span>交接 {obs.totals.handoffs}</span>
        <span>结论 {facts ? `${facts.active}/${facts.total}` : '—'}</span>
        <span>证据 {facts?.evidence ?? 0} 条</span>
        {obs.totals.problems > 0 && <span className="font-semibold text-warning">问题 {obs.totals.problems}</span>}
      </div>
      {obs.turns.map((t, i) => (
        <ObsTurnCard key={`${t.id}-${i}`} turn={t} index={i} />
      ))}
      {facts && facts.rows.length > 0 && <ObsFacts facts={facts} />}
    </div>
  )
}

function ObsTurnCard({ turn, index }: { turn: ObsTurn; index: number }) {
  const empty =
    turn.id === '' &&
    !turn.tools.length &&
    !turn.narrative &&
    !turn.conclusion &&
    !turn.handoffs.length &&
    !turn.states.length &&
    !turn.artifacts.length &&
    !turn.problems.length
  if (empty) return null
  const prelude = turn.id === ''
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3 py-1.5 text-[11.5px] text-ink-3">
        <span className="font-semibold text-ink-1">{prelude ? '开场' : `轮 ${index}`}</span>
        {turn.at && (
          <span>
            {hhmm(turn.at)}
            {turn.endedAt ? `–${hhmm(turn.endedAt)}` : ''}
          </span>
        )}
        {turn.tools.length > 0 && <span>· 工具 {turn.tools.length} 次</span>}
        {turn.stopReason && <span>· 结束：{turn.stopReason}</span>}
      </div>
      <div className="flex flex-col gap-1.5 px-3 py-2">
        {turn.narrative && (
          <div className="text-[12.5px] leading-relaxed text-ink-1">
            <span className="mr-1.5 rounded-full bg-surface-3 px-2 py-px text-[11px] text-ink-3">为何</span>
            <MiniMarkdown text={turn.narrative} />
          </div>
        )}
        {turn.states.map((s, i) => (
          <div key={`st-${i}`} className="text-[11px] text-ink-3">
            状态 {s.state}
            {s.at ? ` · ${hhmm(s.at)}` : ''}
          </div>
        ))}
        {turn.handoffs.map((h, i) => (
          <div key={`ho-${i}`} className="flex gap-2 rounded-md border border-dashed border-ai/25 bg-surface-2 px-2.5 py-1.5">
            <span className="h-fit flex-none whitespace-nowrap rounded-full bg-info/10 px-2 py-px text-[11px] font-semibold text-info">
              {h.channel === 'peer' ? '同伴' : '注入'}
            </span>
            <p className="min-w-0 text-[12.5px] leading-relaxed text-ink-2">
              <MiniMarkdown text={h.text || '（空交接）'} />
            </p>
          </div>
        ))}
        {turn.artifacts.map((a, i) => (
          <div key={`ar-${i}`} className="text-[11.5px] text-ink-2">
            产出{a.tool ? ` · ${a.tool}` : ''}
            {a.at ? ` · ${hhmm(a.at)}` : ''}
            {a.text ? ` · ${a.text.slice(0, 120)}` : ''}
          </div>
        ))}
        {turn.tools.map((t, i) => (
          <ToolBlock key={`tl-${i}`} call={t.call} result={t.result} />
        ))}
        {turn.problems.map((p, i) => (
          <div key={`pb-${i}`} className={`text-[11.5px] ${p.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
            {p.tone === 'error' ? <X className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" /> : <TriangleAlert className="mr-1 inline size-3 -translate-y-px" aria-hidden="true" />}
            {p.text}
            {p.at ? ` · ${hhmm(p.at)}` : ''}
          </div>
        ))}
        {turn.conclusion && turn.conclusion !== turn.narrative && (
          <div className="mt-0.5 flex gap-2 rounded-md bg-success/[0.06] px-2.5 py-1.5 text-[12.5px] leading-relaxed text-ink-1">
            <span className="h-fit flex-none whitespace-nowrap rounded-full bg-success/10 px-2 py-px text-[11px] font-semibold text-success">
              结论
            </span>
            <p className="min-w-0">
              <MiniMarkdown text={turn.conclusion} />
            </p>
          </div>
        )}
      </div>
    </div>
  )
}

function ObsFacts({ facts }: { facts: IntentFactsSummary }) {
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-3 py-1.5 text-[11.5px] text-ink-3">
        <span className="font-semibold text-ink-1">事实与证据</span>
        <span>
          有效 {facts.active} · 撤回 {facts.withdrawn} · 证据 {facts.evidence} 条
          {facts.truncated ? ` · 账本共 ${facts.total} 条` : ''}
        </span>
      </div>
      <div className="flex flex-col gap-1 px-3 py-2">
        {facts.rows.map((row) => (
          <div key={row.id} className={`flex items-center gap-2 text-[12px] ${row.withdrawn ? 'opacity-55' : ''}`}>
            <span className={`flex-none ${row.withdrawn ? 'text-ink-3' : 'text-success'}`}>●</span>
            <span className="min-w-0 flex-1 truncate text-ink-1">{row.title}</span>
            {row.role === 'premise' && <Chip>前提</Chip>}
            {row.withdrawn && <span className="flex-none text-[11px] italic text-ink-3">已撤回</span>}
            <span className="flex-none text-[11px] text-ink-3">{row.evidence} 证据</span>
          </div>
        ))}
        {facts.missingPremises.length > 0 && (
          <div className="text-[11.5px] text-warning">缺失前提 {facts.missingPremises.length} 条</div>
        )}
      </div>
    </div>
  )
}

function Composer({
  enabled,
  text,
  onText,
  attached,
  thumbs,
  onRemoveAttachment,
  onPickFiles,
  onSend,
  sending,
  error,
  mentionOpen,
  mentionIntents,
  onOpenMentions,
  onPickMention,
  onCloseMentions,
}: {
  enabled: boolean
  text: string
  onText: (v: string) => void
  attached: ConsoleAttachment[]
  /** 图片附件的本地预览地址（path → objectURL）；非图片或未上传完成时缺省。 */
  thumbs: Record<string, string>
  onRemoveAttachment: (index: number) => void
  onPickFiles: () => void
  onSend: () => void
  sending: boolean
  error: string
  mentionOpen: boolean
  mentionIntents: Intent[]
  onOpenMentions: (cursorPos: number | null) => void
  onPickMention: (intentID: string) => void
  onCloseMentions: () => void
}) {
  const taRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    const ta = taRef.current
    if (!ta) return
    ta.style.height = 'auto'
    ta.style.height = `${Math.min(ta.scrollHeight, 240)}px`
  }, [text])
  return (
    <div className="relative flex-none border-t border-hairline bg-card px-5 pb-3 pt-2.5">
      {mentionOpen && (
        <div className="absolute bottom-full left-5 right-5 mb-1 overflow-hidden rounded-lg border border-[var(--border)] bg-card shadow-lg">
          <div className="zrcin-eyebrow px-3 pb-1 pt-2.5">引用意图</div>
          <div className="max-h-56 overflow-y-auto pb-1">
            {mentionIntents.length === 0 && <div className="px-3 pb-2 text-[12px] text-ink-3">还没有任何意图</div>}
            {mentionIntents.map((it) => (
              <button
                key={it.id}
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-surface-2"
                onClick={() => onPickMention(it.id)}
              >
                <span className="flex-none font-mono text-[11px] text-ink-3">{it.id}</span>
                <span className="min-w-0 flex-1 truncate text-[12.5px] text-ink-1">{it.title}</span>
                <span className="flex-none text-[11px] text-ink-3">{it.status}</span>
              </button>
            ))}
          </div>
          <button
            className="w-full border-t border-hairline py-1.5 text-[11.5px] text-ink-3 hover:text-ink-1"
            onClick={onCloseMentions}
          >
            取消
          </button>
        </div>
      )}
      {sending && <div className="mb-1.5 text-[11px] text-ink-3">● 助手思考中…</div>}
      {error && <div className="mb-1.5 rounded-md bg-destructive/10 px-3 py-1.5 text-[12px] text-destructive">{error}</div>}
      {attached.length > 0 && (
        <div className="mb-2 flex flex-wrap gap-1.5">
          {attached.map((f, i) => (
            <span key={f.path} className="inline-flex max-w-[min(280px,100%)] items-center gap-1.5 rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-0.5 text-[11.5px] text-ink-2">
              {isImageAttachment(f.mime) && thumbs[f.path] && (
                <img src={thumbs[f.path]} alt="" aria-hidden="true" className="h-6 w-6 flex-none rounded object-cover" />
              )}
              <span className="truncate">{f.name ?? f.path}</span>
              <span className="flex-none font-mono text-[11px] text-ink-3">{f.bytes ? `${Math.round(f.bytes / 1024)}KB` : ''}</span>
              <button className="flex-none text-ink-3 hover:text-destructive" aria-label="移除附件" onClick={() => onRemoveAttachment(i)}>
                <X className="size-3" aria-hidden="true" />
              </button>
            </span>
          ))}
        </div>
      )}
      <div className={`rounded-lg border bg-background ${enabled ? 'border-[var(--input)] focus-within:border-primary' : 'border-[var(--input)] opacity-55'}`}>
        <textarea
          ref={taRef}
          rows={2}
          value={text}
          disabled={!enabled}
          placeholder={enabled ? '向指挥官描述下一步…' : '执行会话只读'}
          onChange={(e) => onText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              onSend()
            }
          }}
          className="block w-full resize-none rounded-t-lg bg-transparent px-3.5 pb-2 pt-2.5 text-[13.5px] leading-relaxed text-ink-1 outline-none disabled:opacity-60"
        />
        <div className="flex min-h-[30px] items-center gap-1 px-1.5 pb-1.5">
          <button
            className="flex h-7 w-7 items-center justify-center rounded-md font-mono text-[15px] font-bold text-ink-3 hover:bg-surface-3 hover:text-ink-1 disabled:opacity-40"
            title="引用意图"
            disabled={!enabled}
            onClick={() => {
              const ta = taRef.current
              if (!ta) return
              onOpenMentions(ta.selectionStart ?? ta.value.length)
            }}
          >
            @
          </button>
          <button
            className="flex h-7 w-7 items-center justify-center rounded-md text-ink-3 hover:bg-surface-3 hover:text-ink-1 disabled:opacity-40"
            title="附加文件（图片 / 文本 / 报告）"
            aria-label="附加文件"
            disabled={!enabled}
            onClick={onPickFiles}
          >
            <Paperclip className="size-3.5" aria-hidden="true" />
          </button>
          <span className="mx-0.5 h-4 w-px bg-hairline" />
          <button
            className="ml-auto rounded-lg bg-primary-solid px-4 py-1.5 text-[12.5px] font-semibold tracking-wide text-primary-foreground hover:opacity-90 disabled:opacity-45"
            disabled={!enabled || sending || !text.trim()}
            onClick={onSend}
          >
            发送
          </button>
        </div>
      </div>
    </div>
  )
}
