import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Check, ChevronDown, ChevronRight, MessageCircleQuestion, Paperclip, Sparkles, UserRound, X } from 'lucide-react'
import { api, ApiError } from '@/lib/api'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { useSessionState } from '@/lib/session-state'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { Page } from '@/components/Page'
import { PlannerRoundBody } from '@/components/PlannerRoundBody'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { OperatorWaitCard } from '@/components/OperatorWaitCard'
import { summarizeIntentFacts, type IntentFactsSummary } from '@/lib/intent-detail'
import { fmtAgo } from '@/lib/format'
import { shortAddress } from '@/lib/ioa'
import type { BoardResponse, ConsoleAttachment, Event, Intent } from '@/lib/types'
import { isImageAttachment } from './attachment.ts'
import { SharedScene } from './SharedScene'
import {
  buildIntentGroups,
  buildFlow,
  consoleRounds,
  findIntent,
  findRun,
  groupGroups,
  GROUP_LABEL,
  GROUP_ORDER,
  hhmm,
  intentProvenanceLine,
  groupOfIntent,
  operatorWaitOf,
  runDuration,
  runForSession,
  toolCallSummary,
  type FlowItem,
  type GroupKey,
  type IntentGroup,
} from './model'
import { buildProcess } from './process'
import { ProcessView } from './ProcessView'
import { SideQuestionSheet } from './SideQuestionSheet'
import { NEAR_BOTTOM_PX, fromBottom, nextPinned, type ScrollSample } from './scroll-follow.ts'
import { useRunEventsStream } from './stream'
import { SubagentsCard } from './SubagentsCard'

// ---------------------------------------------------------------------------
// ConsoleView — the runs panel as one conversation surface (docs/04 M2).
//
// Left column: the commander's assistant-mode session plus one group per
// intent. Right column of an exec session: the process view — the conclusion
// panel on top, the intent's declared facts, one row per model round-trip
// with the full trail on expand, the collapsed event stream at the bottom.
// The commander session keeps the bubble flow, fed by the same journal.
// Bottom: a fixed composer; only the commander session accepts input, and
// every send is one assistant round whose reply streams back through the
// same journal the flow renders.
// ---------------------------------------------------------------------------

type Selection =
  | { kind: 'shared' }
  | { kind: 'commander' }
  | { kind: 'planner' }
  | { kind: 'exec'; runID: string }
  | { kind: 'intent'; intentID: string }

// 确认就是操作员的派发决定：有空位直接起跑；没空位或项目暂停时入队，
// 恢复后由调度器自动起跑。这两句是卡片已确认态与卡片移走后那一行的唯一说法。
const ADOPTED_DISPATCHED = '已确认，已派发'
const ADOPTED_QUEUED = '已确认，暂未起跑：'

export function ConsoleView({
  participantID,
  board,
  onBoardReload,
}: {
  participantID?: string
  /** 外壳统一轮询的 board；本页不再自拉 /api/board（一次轮询一个拥有者）。 */
  board?: BoardResponse
  onBoardReload?: () => void
}) {
  const runs = usePoll(api.runs, 5000)
  const intents = usePoll(api.intents, 5000)
  const location = useConsoleLocation()

  // 默认落在共享现场：账本是全队共用的现场，先看前沿/活跃流/热事实再下钻到
  // 某个会话。选中态在会话里持久，操作员点过commander或某条 run 后刷新保持原样。
  const [selected, setSelected] = useSessionState<Selection>('console.selection', { kind: 'shared' })
  // 窄容器（<@3xl）下会话列表是 disclosure：默认收起，点开看列表，选中即收。
  const [listOpen, setListOpen] = useState(false)
  const [adoptedFlash, setAdoptedFlash] = useState<string>('')
  // 确认后的回执：已派发，或没起跑的原因（并发已满、项目暂停）。
  const [adoptedNote, setAdoptedNote] = useState('')
  // 刚回答过人工请求的意图：卡片撤下后留一行回执，换会话即清。
  const [answeredWait, setAnsweredWait] = useState('')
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
  // 深链是进入页面时的定位，不是持续规则：runs 与 intents 每 5 秒换一次快照，
  // 每次都按地址重选会把操作员从手动点开的会话里拽走——?run= 直达某个执行会话，
  // 点开commander读记录，下一次数据变化（事件数、运行状态）就跳回那个执行会话。
  // 所以同一个地址只应用一次；数据还没到、解析不出目标时才留待下一次数据。
  const params = new URLSearchParams(location.search)
  const deepLinkKey = `${params.toString()}|${participantID ?? ''}`
  const appliedDeepLink = useRef('')
  useEffect(() => {
    if (appliedDeepLink.current === deepLinkKey) return
    const runID = params.get('run')
    const sessionID = params.get('session')
    const intentID = params.get('intent')
    const participant = participantID ?? params.get('participant')
    if (runID) {
      if (findRun(allRuns, runID)) {
        setSelected({ kind: 'exec', runID })
        appliedDeepLink.current = deepLinkKey
      }
    } else if (sessionID) {
      const r = runForSession(allRuns, sessionID)
      if (r) {
        setSelected({ kind: 'exec', runID: r.id })
        appliedDeepLink.current = deepLinkKey
      }
    } else if (intentID) {
      const g = groups.find((x) => x.intent.id === intentID)
      if (g) {
        // 没有执行会话的意图：选中意图视图（右栏只读卡片）。
        if (g.runs.length) setSelected({ kind: 'exec', runID: g.runs[0].id })
        else setSelected({ kind: 'intent', intentID })
        appliedDeepLink.current = deepLinkKey
      }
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
      appliedDeepLink.current = deepLinkKey
    } else {
      appliedDeepLink.current = deepLinkKey
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [deepLinkKey, runs.data, intents.data])

  const selectedRun = selected.kind === 'exec' ? findRun(allRuns, selected.runID) : undefined
  const selectedIntent =
    selected.kind === 'exec' && selectedRun?.intent_id ? findIntent(allIntents, selectedRun.intent_id) : undefined
  // 等人工：回执未交时这个执行会话还是一个待回答的问题，回答就放在会话里。
  const operatorWait = selectedIntent ? operatorWaitOf(selectedIntent) : undefined
  // 意图选中态：没有执行会话的意图，右栏只读展示。
  const sessionlessIntent = selected.kind === 'intent' ? findIntent(allIntents, selected.intentID) : undefined

  // ---- one active stream: the selected exec run, or the newest assistant round ----
  // The send below pins the run id the POST just returned, so the stream attaches
  // before the 5s runs poll notices the round. Without it the first seconds of a
  // reply were read from a round the page had not listed yet.
  const [awaitingRound, setAwaitingRound] = useState<{ runID?: string; since: number } | null>(null)
  const sentRunID = awaitingRound?.runID
  // 意图选中态不连任何 run 的事件流。
  const newestRound = rounds[0]
  const activeStreamRunID =
    selected.kind === 'exec'
      ? selected.runID
      : selected.kind === 'commander'
        ? (sentRunID ?? newestRound?.id ?? null)
        : null
  const { events: streamEvents, status: streamStatus } = useRunEventsStream(activeStreamRunID)

  // The events on screen the moment the run id changes still belong to the
  // previous round. `send` awaits runs.reload(), so "the sent run is listed"
  // is the moment the stream is genuinely this round's — only then may its
  // events end the wait. A round that fails writes an `error` row instead.
  const roundSettled = sentRunID !== undefined && rounds.some((r) => r.id === sentRunID)
  const roundHasReply =
    roundSettled &&
    streamEvents.some(
      (e) => e.kind === 'message_delta' || (e.kind === 'message' && (!e.role || e.role === 'assistant')),
    )
  const roundFailed = roundSettled && streamEvents.some((e) => e.kind === 'error')
  // No run id yet (the POST is in flight) is still a wait.
  const awaitingReply = Boolean(awaitingRound) && !roundHasReply

  useEffect(() => {
    if (!awaitingRound?.runID) return
    if (roundHasReply || roundFailed) setAwaitingRound(null)
  }, [awaitingRound, roundHasReply, roundFailed])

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
  // 加载函数把意图 ID 随结果一起返回，意图 ID 进轮询依赖，视图只采用键与
  // 当前选中意图一致的数据（照 Traffic / Evidence 的现成做法）：切换会话
  // 立即触发加载，旧会话晚到的返回不给新会话当事实。
  const detail = usePoll(
    useCallback(
      async () =>
        selectedIntentID
          ? { intentID: selectedIntentID, detail: await api.intent(selectedIntentID) }
          : { intentID: selectedIntentID, detail: null },
      [selectedIntentID],
    ),
    8000,
    [selectedIntentID],
  )
  const factsSummary = useMemo(() => {
    const d = detail.data
    if (!d || d.intentID !== selectedIntentID || !d.detail) return null
    return summarizeIntentFacts(d.detail.facts ?? [], { total: d.detail.facts_total })
  }, [detail.data, selectedIntentID])

  // ---- composer ----
  const [text, setText] = useState('')
  const [attached, setAttached] = useState<ConsoleAttachment[]>([])
  // 图片附件的本地缩略预览：上传响应与所选文件同序，图片用本地的
  // objectURL 直接预览，不需要新的读回接口。发送或移除时释放。
  const [thumbs, setThumbs] = useState<Record<string, string>>({})
  const [sending, setSending] = useState(false)
  const [composerError, setComposerError] = useState('')
  const [sessionFilter, setSessionFilter] = useSessionState('console.search', '')
  // 左栏分组折叠（commander入口除外，全部组可收可展），选择在本页持久。
  const [collapsedGroups, setCollapsedGroups] = useSessionState<Partial<Record<GroupKey, boolean>>>(
    'console.groupsCollapsed',
    {},
  )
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
  // 上一次滚动采样：吸底判定（scroll-follow 的 nextPinned）要拿上一次的
  // 离底距离和这次的比，离底 = scrollHeight − scrollTop − clientHeight，
  // 三个字段都得记。null 表示切换会话后还没有可比较的采样。
  const prevScrollRef = useRef<ScrollSample | null>(null)
  const [showJump, setShowJump] = useState(false)
  // 写吸底状态的唯一入口，同时切滚动容器的 overflow-anchor：吸底期间设成
  // none，取消吸底设回 auto。浏览器的滚动锚定默认会在内容变化时自己挪位置
  // 补偿，吸底判定（nextPinned）分不出它和人滚的：长回放启动时实测，刚贴
  // 到底 scrollTop 402，17 毫秒后位置自己变成 406，而那次提交内容长了
  // 625px，「位置变了且离底变远」成立，跟随被当成上滚取消。吸底期间贴底
  // 由页面负责，不需要锚定；取消吸底后操作员上去读历史，锚定交还给浏览器
  // 补偿内容上方的变化，读的位置不跳。
  const setPinned = (value: boolean) => {
    pinnedRef.current = value
    const el = scrollRef.current
    if (el) el.style.overflowAnchor = value ? 'none' : 'auto'
  }

  const adoptDraft = async (id: string) => {
    try {
      const out = await api.adoptIntent(id)
      setAdoptedFlash(id)
      setAdoptedNote(out.dispatched ? ADOPTED_DISPATCHED : `${ADOPTED_QUEUED}${out.reason ?? ''}`)
      await Promise.all([intents.reload(), runs.reload()])
      // 派发了就跟着看这轮执行，不让操作员再找一遍。
      if (out.dispatched && out.run_id) selectSession({ kind: 'exec', runID: out.run_id })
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

  // 共享现场的「派发」是操作员显式决定：走普通准入（runIntent），热度只排序，
  // 不拦也不代替这次点击。回执只承诺服务器实际返回的事——起跑的 run id，或
  // 被拒原因（并发已满、项目暂停等）；派发了就跟着看这轮执行。
  const [dispatchingID, setDispatchingID] = useState('')
  const [dispatchNote, setDispatchNote] = useState('')
  const dispatchFrontier = async (intentID: string) => {
    if (dispatchingID) return
    setDispatchingID(intentID)
    setDispatchNote('')
    try {
      const out = await api.runIntent(intentID)
      setDispatchNote(`已派发：${out.run_id}`)
      await Promise.all([runs.reload(), intents.reload()])
      onBoardReload?.()
      selectSession({ kind: 'exec', runID: out.run_id })
    } catch (e) {
      setDispatchNote(`派发失败：${e instanceof ApiError ? e.message : '未知原因'}`)
    } finally {
      setDispatchingID('')
    }
  }

  const onScroll = () => {
    const el = scrollRef.current
    if (!el) return
    const pos = { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight }
    // 判定交给 scroll-follow 的纯函数：贴底带内吸底不论方向（内容变短被
    // 浏览器夹回底部、在贴底带里挪动都保持吸底）；贴底带外位置变了且离底
    // 比上一次远才取消吸底（事实行跳转 scrollTop 变大也成立，回放的晚到
    // 回声 scrollTop 没动不算）；其余滚动事件不动吸底状态。
    setPinned(nextPinned(pinnedRef.current, prevScrollRef.current, pos))
    prevScrollRef.current = pos
    // 「回到最新」= 已取消吸底且不在底部。吸底只被上面那条取消规则达成，
    // 所以吸底期间内容增长或变短造成的一瞬间「不在底部」不会让按钮闪出来。
    setShowJump(!pinnedRef.current && fromBottom(pos) >= NEAR_BOTTOM_PX)
  }
  const scrollToLatest = () => {
    const el = scrollRef.current
    if (!el) return
    el.scrollTop = el.scrollHeight
    setPinned(true)
    prevScrollRef.current = { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight }
    setShowJump(false)
  }
  // New content follows only while the operator is at the bottom; opening a
  // session lands on the latest — except a finished exec run: at the moment
  // of the switch the content is still one screen tall (distance-from-bottom
  // 0, which the bottom band reads as pinned) and the replay arriving a
  // moment later would drag the view to the bottom (measured scrollTop
  // 0 → 437 → 761 → 1128), so the follow returns early there and the view
  // stays at the top where the switch put it.
  // The follow is a layout effect: content growth and the catch-up scroll
  // complete in the same task, so a scroll event never observes the
  // grew-but-not-followed intermediate state (with a plain effect the third
  // scroll event was exactly that). And it judges with the current position
  // before following: scroll events dispatch a frame late, so content
  // landing right after the operator started scrolling up would otherwise
  // yank the view back (measured: 600px up, back at the bottom within
  // 300ms).
  // Pinned growth has three sources: the journal (flowLength), the intent's
  // fact rows (factsSummary — the facts list sits above the step list and
  // grows when the executor registers new facts), and the 思考中 row, which
  // appears on the send click before any journal event for the new round.
  const flowLength =
    (selected.kind === 'exec' ? execEvents.length : commanderEvents.length) + drafts.length + (awaitingReply ? 1 : 0)
  const finishedExec = selected.kind === 'exec' && selectedRun !== undefined && selectedRun.status !== 'running'
  useLayoutEffect(() => {
    const el = scrollRef.current
    // 意图选中态与已结束的执行会话一样停在顶部：内容没有「最新」可跟。
    if (!el || selected.kind === 'intent' || finishedExec) return
    // 共享现场是账本视角，从顶部读前沿/活跃流/热事实，不做新内容吸底跟随。
    if (selected.kind === 'shared') return
    const pos = { scrollTop: el.scrollTop, scrollHeight: el.scrollHeight, clientHeight: el.clientHeight }
    setPinned(nextPinned(pinnedRef.current, prevScrollRef.current, pos))
    if (pinnedRef.current) scrollToLatest()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [flowLength, factsSummary, selected.kind, selected.kind === 'exec' ? selected.runID : 'commander', finishedExec])
  useEffect(() => {
    // 切换会话后第一次滚动事件不和上一个会话的滚动采样比较。
    prevScrollRef.current = null
    const finished = selected.kind === 'exec' && selectedRun && selectedRun.status !== 'running'
    // 意图选中态与已结束的执行会话相同：滚到顶部、取消吸底、不跟随。
    // 共享现场同此——账本视角从顶部读起。
    if (finished || selected.kind === 'intent' || selected.kind === 'shared') {
      setPinned(false)
      setShowJump(false)
      const el = scrollRef.current
      if (el) el.scrollTop = 0
      return
    }
    setPinned(true)
    requestAnimationFrame(scrollToLatest)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected.kind, selected.kind === 'exec' ? selected.runID : selected.kind === 'intent' ? selected.intentID : 'commander'])
  // A run that turns running while watched resumes the pinned follow and
  // jumps to the newest content.
  useEffect(() => {
    if (selectedRun?.status === 'running') {
      setPinned(true)
      setShowJump(false)
      scrollToLatest()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedRun?.status])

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
    const startedAt = Date.now()
    // The bubble starts on the click, not when the POST answers: the wait the
    // operator notices begins here. The returned run id then pins the stream.
    setAwaitingRound({ since: startedAt })
    setSending(true)
    setComposerError('')
    try {
      const out = await api.consoleMessage({
        text: value,
        attachments: attached.length ? attached : undefined,
        idempotency_key: crypto.randomUUID(),
      })
      setAwaitingRound({ runID: out.run_id, since: startedAt })
      setText('')
      setAttached([])
      setThumbs((prev) => {
        for (const url of Object.values(prev)) URL.revokeObjectURL(url)
        return {}
      })
      setPinned(true)
      await runs.reload()
    } catch (e) {
      setAwaitingRound(null)
      setComposerError(e instanceof ApiError ? e.message : '发送失败')
    } finally {
      setSending(false)
    }
  }

  // ---- left column ----
  // 列表里选中会话：窄容器下同时收起 disclosure；桌面无感。
  // 手动选择接管地址：深链参数不再代表当前视图，去掉它们，刷新与前进后退
  // 才不会把操作员送回地址里那个执行会话。
  const selectSession = (next: Selection) => {
    setSelected(next)
    setListOpen(false)
    setAnsweredWait('')
    const rest = new URLSearchParams(location.search)
    let dropped = false
    for (const key of ['run', 'session', 'intent', 'participant']) {
      if (rest.has(key)) {
        rest.delete(key)
        dropped = true
      }
    }
    appliedDeepLink.current = `${rest.toString()}|${participantID ?? ''}`
    if (dropped) {
      const query = rest.toString()
      navigate(`${location.pathname}${query ? `?${query}` : ''}${location.hash}`, true)
    }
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
          placeholder="搜索 run / executor / 会话 / 意图标题"
          className="w-full rounded-md border border-[var(--input)] bg-card px-2.5 py-1.5 text-ui text-ink-1 outline-none focus:border-primary"
        />
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3">
        <button
          onClick={() => selectSession({ kind: 'shared' })}
          className={`mb-1 w-full rounded-md px-2.5 py-2 text-left transition-colors ${
            selected.kind === 'shared' ? 'bg-surface-3 zrcin-selected' : 'hover:bg-surface-3'
          }`}
        >
          <div className="flex items-center gap-2">
            <span className="text-ui font-medium text-ink-1">共享现场</span>
            <span className="ml-auto rounded-full bg-surface-2 px-2 py-px text-meta text-ink-3">默认</span>
          </div>
          <div className="mt-0.5 text-meta text-ink-3">前沿 · 活跃流 · 热事实</div>
        </button>
        <button
          onClick={() => selectSession({ kind: 'commander' })}
          className={`mb-1 w-full rounded-md px-2.5 py-2 text-left transition-colors ${
            selected.kind === 'commander' ? 'bg-surface-3 zrcin-selected' : 'hover:bg-surface-3'
          }`}
        >
          <div className="flex items-center gap-2">
            <span className="text-ui font-medium text-ink-1">commander</span>
            {shownDrafts.length > 0 && <span className="ml-auto h-1.5 w-1.5 rounded-full bg-primary" />}
          </div>
          {/* 第二行常在：没有草案也没有回合时给一句固定说明，卡片与「共享现场」
              同高——条件渲染会在空项目下塌成一行，看着像被压窄了。 */}
          <div className="mt-0.5 text-meta text-ink-3">
            {shownDrafts.length > 0
              ? `意图建议 ${shownDrafts.length} 条待确认`
              : rounds.length > 0
                ? `最近回合 ${rounds[0].id}`
                : '助手会话 · 可对话'}
          </div>
        </button>
        {/* 规划者与指挥官是同级角色：入口与 commander 同形同高，选中后在右栏
            读最近一轮的判定与产出（规划轮不是会话，不进意图分组）。 */}
        <button
          onClick={() => selectSession({ kind: 'planner' })}
          className={`mb-1 w-full rounded-md px-2.5 py-2 text-left transition-colors ${
            selected.kind === 'planner' ? 'bg-surface-3 zrcin-selected' : 'hover:bg-surface-3'
          }`}
        >
          <div className="flex items-center gap-2">
            <span className="text-ui font-medium text-ink-1">planner</span>
            {board?.planner?.error && <span className="ml-auto h-1.5 w-1.5 rounded-full bg-caution" />}
          </div>
          <div className="mt-0.5 text-meta text-ink-3">
            {board?.planner?.at
              ? `最近规划 ${board.planner.intents?.length ?? 0} 条 · ${fmtAgo(board.planner.at)}`
              : '还没有规划轮'}
          </div>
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
                <span className="zrcin-nums ml-auto text-meta text-ink-3">{visible.length}</span>
              </button>
              {!collapsed &&
                visible.map(({ intent, runs: intentRuns }) =>
                  // 没有执行会话的意图：与有会话的卡片同结构，条目在右栏
                  // 打开只读视图。
                  intentRuns.length === 0 ? (
                    <div key={intent.id} className="mb-1 rounded-md border border-hairline bg-card">
                      <div className="flex items-center gap-1.5 px-2.5 pb-0.5 pt-1.5">
                        <StatusDot group={key} />
                        <span className="truncate text-ui font-medium text-ink-1">{intent.title}</span>
                      </div>
                      <button
                        onClick={() => selectSession({ kind: 'intent', intentID: intent.id })}
                        className={`w-full rounded-md px-2.5 py-1.5 text-left transition-colors ${
                          selected.kind === 'intent' && selected.intentID === intent.id
                            ? 'bg-surface-3 zrcin-selected'
                            : 'hover:bg-surface-2'
                        }`}
                      >
                        <div className="truncate text-meta text-ink-2">
                          {intentProvenanceLine(intent) || GROUP_LABEL[key]}
                        </div>
                        <div className="truncate text-meta text-ink-3">
                          创建于 {new Date(intent.created_at).toLocaleString()}
                        </div>
                      </button>
                    </div>
                  ) : (
                    <div key={intent.id} className="mb-1 rounded-md border border-hairline bg-card">
                      <div className="flex items-center gap-1.5 px-2.5 pb-0.5 pt-1.5">
                        <StatusDot group={key} />
                        <span className="truncate text-ui font-medium text-ink-1">{intent.title}</span>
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
                          <div className="truncate text-meta text-ink-2">
                            {r.id} · {r.events ?? 0} 条
                          </div>
                          <div className="truncate text-meta text-ink-3">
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
  // 单一时间线：journal 事件按时间交错（docs/04 §7）。事实只属于执行会话的
  // 过程视图，气泡流不再穿插结论行。
  const flow = useMemo(() => buildFlow(commanderEvents), [commanderEvents])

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
        {/* The inbox row and the unread alert both open this session, so the
            answer sits here too: a direction held on the operator is answered
            where its work can be read. */}
        {operatorWait && (
          <OperatorWaitCard
            item={{ intent_id: selectedIntent.id, title: selectedIntent.title, status: selectedIntent.status, request: operatorWait }}
            onComplete={() => { setAnsweredWait(selectedIntent.id); void intents.reload(); void runs.reload() }}
          />
        )}
        {!operatorWait && answeredWait === selectedIntent.id && (
          <p className="px-1 text-caption text-success" role="status">人工回执已提交，等待原意图恢复</p>
        )}
        {/* Subagent instances live in the registry only while the run is
            going; after it ends the card would just occupy the space above
            the conclusion saying nothing is running. */}
        {selectedRun?.status === 'running' && <SubagentsCard run={selectedRun} />}
      </section>
    ) : null

  // 意图选中态的正文：没有执行会话的意图，右栏只读展示。
  const sessionlessCard =
    selected.kind === 'intent' && sessionlessIntent ? (
      <section className="flex flex-col gap-2.5 px-5 pb-1 pt-3.5">
        <div className="overflow-hidden rounded-lg border border-hairline bg-card">
          <div className="flex flex-wrap items-center gap-1.5 px-3.5 py-2">
            <Chip>{sessionlessIntent.status === 'draft' ? '来源：助手建议（待确认）' : `来源：${sessionlessIntent.created_by_participant_id ?? '操作员'}`}</Chip>
            {sessionlessIntent.eval && <Chip>验收：{sessionlessIntent.eval}</Chip>}
          </div>
          {sessionlessIntent.description && (
            <div className="border-t border-hairline px-3.5 py-2 text-caption text-ink-2">
              <MiniMarkdown text={sessionlessIntent.description} />
            </div>
          )}
          <div className="border-t border-hairline px-3.5 py-1.5 text-meta text-ink-3">
            创建于 {new Date(sessionlessIntent.created_at).toLocaleString()}
          </div>
        </div>
      </section>
    ) : null

  const assistantCard =
    selected.kind === 'commander' ? (
      <section className="px-5 pb-1 pt-3.5">
        <div className="text-caption text-ink-3">
          每回合携带：项目三份文档原文、账本摘要（意图 {allIntents.length} 条、最近的事实；草案 {shownDrafts.length} 条待确认）、@ 引用的意图全文与其事实。
        </div>
      </section>
    ) : null

  // 规划轮正文：与图谱的 planner 卡共用 PlannerRoundBody，同一份 board 数据；
  // 它没有对话、也不接受输入，右栏只读展示最近一轮。
  const plannerCard =
    selected.kind === 'planner' ? (
      <section className="px-5 pb-2 pt-3.5">
        <div className="text-caption text-ink-3">
          规划者与指挥官同级：一轮只读账本与项目文档，登记下一步意图；这里是最近一轮的判定与产出。
        </div>
        <div className="mt-3 rounded-lg border border-hairline bg-card px-3.5 py-3">
          <PlannerRoundBody round={board?.planner} onRefresh={() => onBoardReload?.()} />
        </div>
        {/* 轮次是项目数据，落盘后重启也在：更早的轮次按时间倒序列出，标题句可读，
            完整 reason 在 title 里，避免把右栏变成第二份日志。 */}
        {(board?.planner_history?.length ?? 0) > 1 && (
          <div className="mt-4">
            <div className="zrcin-eyebrow mb-1.5">更早的轮次</div>
            <ol className="space-y-1">
              {board!.planner_history!.slice(1).map((round) => (
                <li
                  key={round.at}
                  className="flex items-center gap-2 rounded-md border border-hairline bg-card px-3 py-1.5 text-meta"
                >
                  <span className="zrcin-nums shrink-0 font-mono text-ink-3">{hhmm(round.at)}</span>
                  <span className="shrink-0 text-ink-3">
                    {round.trigger === 'auto' ? '自动' : round.trigger === 'operator' ? '操作员' : '—'}
                  </span>
                  <span className="shrink-0 rounded-full bg-surface-3 px-1.5 text-ink-2">
                    {round.error ? '失败' : `${round.intents?.length ?? 0} 条`}
                  </span>
                  <span
                    className="min-w-0 flex-1 truncate text-ink-2"
                    title={round.error || round.reason || ''}
                  >
                    {round.error || round.reason || '—'}
                  </span>
                </li>
              ))}
            </ol>
          </div>
        )}
      </section>
    ) : null

  // 旁路提问（docs/04「旁路提问」）：只在执行会话挂；剩余次数随会话取，
  // 问答回来后刷新。
  const sideSession = selected.kind === 'exec' ? selectedRun?.session_id : undefined
  const [sideSheetOpen, setSideSheetOpen] = useState(false)
  const [sideRemaining, setSideRemaining] = useState<number | null>(null)
  useEffect(() => {
    if (!sideSession) {
      setSideRemaining(null)
      return
    }
    let live = true
    api.sideQuestions(sideSession).then(
      (list) => {
        if (live) setSideRemaining(list.remaining)
      },
      () => {
        if (live) setSideRemaining(null)
      },
    )
    return () => {
      live = false
    }
  }, [sideSession, sideSheetOpen])

  const headerMeta =
    selected.kind === 'shared'
      ? board
        ? `待领活 ${board.frontier?.length ?? 0} · 在跑 ${board.runs.running} · 热事实 ${board.hot_facts?.length ?? 0}`
        : '账本视角'
      : selected.kind === 'exec' && selectedRun
        ? `${selectedRun.id} · ${selectedRun.model || selectedRun.provider || selectedRun.node} · ${runDuration(selectedRun)} · ${events.length} 条事件`
        : selected.kind === 'intent'
          ? sessionlessIntent
            ? intentProvenanceLine(sessionlessIntent)
            : ''
          : selected.kind === 'planner'
            ? board?.planner?.at
              ? `${fmtAgo(board.planner.at)} · ${board.planner.intents?.length ?? 0} 条意图${board.planner.model ? ` · ${board.planner.model}` : ''}`
              : '还没有规划轮'
            : newestRound
              ? `最新回合 ${newestRound.id} · ${rounds.length} 回合`
              : '尚无回合'

  return (
    <Page title="会话" scroll={false} className="@container">
      {/* 会话页是一整块工作面：左右与外层同一条边（根壳 p-3 + gap-3 就是
          唯一页边，页头也落在这一条边上），卡片本身圆角、发丝边与
          shadow-soft，和页头同一种浮置语言。顶部 pt-3 是页头与工作面之间的
          块间距；底部交给根壳留白。 */}
      <div className="flex h-full min-h-0 flex-col pt-3">
        <div className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-hairline bg-card shadow-soft @3xl:flex-row">
          <WorkspaceSidebar label="会话" summary={`${sessionCount} 条`} expanded={listOpen} onToggle={() => setListOpen((v) => !v)} className="@3xl:w-[clamp(240px,26%,300px)]">
            {sessionList}
          </WorkspaceSidebar>
          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
            <div className="flex min-h-[44px] flex-none items-center gap-2.5 border-b border-hairline bg-card px-5 py-2.5">
              <h1 className="truncate text-h4 font-semibold text-ink-1">
                {selected.kind === 'shared'
                  ? '共享现场'
                  : selected.kind === 'exec'
                    ? selectedIntent?.title ?? selectedRun?.id ?? '执行会话'
                    : selected.kind === 'intent'
                      ? sessionlessIntent?.title ?? '意图'
                      : selected.kind === 'planner'
                        ? 'planner'
                        : 'commander'}
              </h1>
              {selected.kind === 'exec' && selectedRun && (
                <span
                  className={`rounded-full px-2.5 py-0.5 text-meta font-semibold ${
                    selectedRun.status === 'running' ? 'bg-success/10 text-success' : 'bg-surface-3 text-ink-2'
                  }`}
                >
                  {selectedRun.status === 'running' ? '运行中' : selectedRun.status ?? ''}
                </span>
              )}
              {/* 没有执行会话的意图：页头状态标签用所在分组的状态标签。 */}
              {selected.kind === 'intent' && sessionlessIntent && (
                <span className="rounded-full bg-surface-3 px-2.5 py-0.5 text-meta font-semibold text-ink-2">
                  {GROUP_LABEL[groupOfIntent(sessionlessIntent)]}
                </span>
              )}
              <span className="truncate text-meta text-ink-3">{headerMeta}</span>
              {selected.kind === 'exec' && sideRemaining !== null && (
                <span className="whitespace-nowrap text-meta text-ink-3">
                  旁路剩余 <span className="zrcin-nums font-mono">{sideRemaining}</span> 次
                </span>
              )}
              {selected.kind === 'exec' && selectedRun && (
                <button
                  type="button"
                  aria-label="旁路提问"
                  title="旁路提问"
                  className="ml-auto flex size-6 shrink-0 items-center justify-center rounded text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  onClick={() => setSideSheetOpen(true)}
                >
                  <MessageCircleQuestion aria-hidden="true" className="size-4" />
                </button>
              )}
              {streamStatus === 'live' && <span className="ml-auto whitespace-nowrap text-meta text-success">● SSE 已连接</span>}
              {streamStatus === 'closed' && <span className="ml-auto whitespace-nowrap text-meta text-ink-3">● 已结束</span>}
              {streamStatus === 'error' && <span className="ml-auto whitespace-nowrap text-meta text-destructive">● 流中断</span>}
            </div>

          <div ref={scrollRef} onScroll={onScroll} className="min-h-0 flex-1 overflow-y-auto">
            {selected.kind === 'shared' && (
              <SharedScene
                board={board}
                runs={allRuns}
                onOpenIntent={(id) => selectSession({ kind: 'intent', intentID: id })}
                onOpenRun={(runID) => selectSession({ kind: 'exec', runID })}
                onDispatch={(id) => void dispatchFrontier(id)}
                dispatchingID={dispatchingID}
                dispatchNote={dispatchNote}
              />
            )}
            {assistantCard}
            {plannerCard}
            {cards}
            {sessionlessCard}
            {selected.kind === 'commander' && (
              <FlowView
                items={flow}
                empty={commanderEvents.length === 0 && !awaitingReply}
                commander
                waitingSince={awaitingReply ? awaitingRound?.since : undefined}
                onEditLast={(t) => {
                  setText(t)
                  setComposerError('')
                }}
              />
            )}
            {selected.kind === 'exec' && process && (
              <ProcessView process={process} run={selectedRun} facts={factsSummary} events={execEvents} running={selectedRun?.status === 'running'} />
            )}
            {selected.kind === 'commander' && (
              <div className="px-5 pb-2">
                {shownDrafts
                  .map((d) => (
                    <DraftCard
                      key={d.id}
                      intent={d}
                      adopted={adoptedFlash === d.id}
                      note={adoptedNote}
                      onAdopt={() => adoptDraft(d.id)}
                      onRewrite={() => {
                        setText(`${d.title}\n${d.description ?? ''}`.trim())
                      }}
                      onDrop={() => void dropDraft(d.id)}
                    />
                  ))}
                {adoptedFlash && <div className="mt-1 text-center text-meta text-success">{adoptedNote}</div>}
              </div>
            )}
          </div>

          {showJump && (selected.kind === 'commander' || selectedRun?.status === 'running') && (
            <button
              onClick={scrollToLatest}
              className="absolute bottom-3 right-6 z-10 rounded-full border border-[var(--border)] bg-card px-3.5 py-1 text-caption font-semibold text-ink-2 shadow-lg hover:border-primary hover:text-ink-1"
            >
              ↓ 回到最新
            </button>
          )}

          <Composer
            enabled={selected.kind === 'commander'}
            placeholder={selected.kind === 'shared' ? '共享现场只读' : selected.kind === 'intent' ? '意图只读' : selected.kind === 'planner' ? '规划轮只读' : '执行会话只读'}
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
          </div>
        </div>
      </div>
      {selected.kind === 'exec' && sideSession && (
        <SideQuestionSheet
          open={sideSheetOpen}
          onOpenChange={setSideSheetOpen}
          sessionID={sideSession}
          remaining={sideRemaining}
          onAnswered={(remainingValue: number) => setSideRemaining(remainingValue)}
        />
      )}
    </Page>
  )
}

// ---------------------------------------------------------------------------
// Pieces
// ---------------------------------------------------------------------------

function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="rounded-full border border-hairline bg-surface-2 px-2 py-px text-meta text-ink-2">{children}</span>
  )
}

function StatusDot({ group }: { group: GroupKey }) {
  const cls: Record<GroupKey, string> = {
    running: 'bg-success motion-safe:animate-pulse',
    operator: 'bg-warning',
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
  waitingSince,
}: {
  items: FlowItem[]
  empty: boolean
  commander: boolean
  onEditLast: (text: string) => void
  /** Epoch ms the operator's message was sent; renders the wait bubble after
   *  the last item until the round's first assistant event lands. */
  waitingSince?: number
}) {
  const lastUserIndex = (() => {
    for (let i = items.length - 1; i >= 0; i--) if (items[i].type === 'user') return i
    return -1
  })()
  if (empty) {
    return (
      <div className="px-5 py-10 text-center">
        <div className="mx-auto flex max-w-md items-center justify-center gap-2.5 text-meta text-ink-3">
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
              <Avatar tone="op">
                <UserRound className="h-4 w-4" aria-hidden="true" />
              </Avatar>
              <div className="flex min-w-0 max-w-[min(72ch,78%)] flex-col items-end gap-1">
                <div className="rounded-[10px] rounded-br-sm bg-info/10 px-3.5 py-2 text-body text-ink-1">
                  <MiniMarkdown text={text} />
                </div>
                <div className="flex gap-1.5 opacity-0 transition-opacity group-hover:opacity-100">
                  <button
                    className="rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-px text-meta text-ink-2 hover:border-primary hover:text-ink-1"
                    onClick={() => void navigator.clipboard?.writeText(text)}
                  >
                    复制
                  </button>
                  {commander && i === lastUserIndex && (
                    <button
                      className="rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-px text-meta text-ink-2 hover:border-primary hover:text-ink-1"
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
              <Avatar tone="assistant">
                <Sparkles className="h-4 w-4" aria-hidden="true" />
              </Avatar>
              <div className="min-w-0 max-w-[min(72ch,78%)] flex-col">
                <div className="rounded-[10px] rounded-bl-sm border border-[var(--border)] bg-card px-3.5 py-2 text-body text-ink-1">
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
              <div className="mt-0.5 flex h-7 w-7 flex-none items-center justify-center rounded-full border border-ai/25 bg-ai/12 text-meta font-bold tracking-wide text-ai">
                IOA
              </div>
              <div className="min-w-0 max-w-[min(72ch,78%)]">
                <div className="rounded-[10px] rounded-bl-sm border border-dashed border-ai/25 bg-surface-2 px-3.5 py-2 text-ui text-ink-1">
                  <div className="mb-1 flex flex-wrap items-center gap-1.5 text-meta text-ink-3">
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
              <span className="h-fit flex-none whitespace-nowrap rounded-full bg-info/10 px-2 py-px text-meta font-semibold text-info">
                {item.channel === 'peer' ? '同伴' : '注入'}
              </span>
              <p className="min-w-0 text-ui leading-relaxed text-ink-2">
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
              <span className="min-w-0 flex-1 truncate text-ui font-medium text-ink-1">{row.title}</span>
              {row.withdrawn && <span className="flex-none text-meta italic text-ink-3">已撤回</span>}
              <span className="flex-none text-meta text-success">{row.evidence} 条证据</span>
            </div>
          )
        }
        if (item.type === 'tool') {
          return <ToolBlock key={i} call={item.call} result={item.result} />
        }
        return (
          <div key={i} className="my-1.5 flex items-center justify-center gap-2.5 text-meta text-ink-3">
            <span className="h-px w-14 bg-hairline" />
            <span className={item.tone === 'error' ? 'text-destructive' : item.tone === 'warn' ? 'text-warning' : ''}>
              {item.text}
              {item.at ? ` · ${hhmm(item.at)}` : ''}
            </span>
            <span className="h-px w-14 bg-hairline" />
          </div>
        )
      })}
      {waitingSince !== undefined && <ThinkingRow since={waitingSince} />}
    </div>
  )
}

/** The wait between sending and the round's first assistant event. Measured
 *  rounds spent 20–70s there with nothing on screen; the row says what is
 *  happening and how long, and never invents progress. */
function ThinkingRow({ since }: { since: number }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const id = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(id)
  }, [])
  const seconds = Math.max(0, Math.floor((now - since) / 1000))
  return (
    <div className="flex items-start gap-2.5">
      <Avatar tone="assistant">
        <Sparkles className="h-4 w-4" aria-hidden="true" />
      </Avatar>
      <div className="min-w-0 max-w-[min(72ch,78%)]">
        <div className="rounded-[10px] rounded-bl-sm border border-[var(--border)] bg-card px-3.5 py-2 text-body text-ink-1">
          <span className="inline-flex items-center gap-2">
            <span className="flex items-center gap-1" aria-hidden="true">
              <span className="h-1.5 w-1.5 rounded-full bg-ink-3 motion-safe:animate-pulse" />
              <span className="h-1.5 w-1.5 rounded-full bg-ink-3 motion-safe:animate-pulse [animation-delay:150ms]" />
              <span className="h-1.5 w-1.5 rounded-full bg-ink-3 motion-safe:animate-pulse [animation-delay:300ms]" />
            </span>
            <span className="text-meta text-ink-3">
              commander思考中
              <span aria-hidden="true" className="zrcin-nums font-mono"> · {seconds}s</span>
            </span>
            <span role="status" aria-live="polite" className="sr-only">
              commander思考中，回复到达后显示在这里
            </span>
          </span>
          {seconds >= 20 && (
            <p className="mt-1 text-meta text-ink-3">模型仍在生成，通常需要 20–60 秒；消息已送达，不用重发。</p>
          )}
        </div>
      </div>
    </div>
  )
}

function Avatar({ tone, children }: { tone: 'op' | 'assistant'; children: ReactNode }) {
  return (
    <div
      title={tone === 'op' ? '操作员' : 'commander'}
      className="mt-0.5 flex h-7 w-7 flex-none items-center justify-center rounded-lg border border-hairline bg-surface-2 text-ink-3"
    >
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
    <div className={`mt-1.5 overflow-hidden rounded-lg border text-ui ${ok === false ? 'border-destructive/50' : 'border-[var(--border)]'} bg-surface-2`}>
      <button className="flex w-full items-center gap-2 px-2.5 py-1.5 text-left font-mono text-caption" onClick={() => setOpen((v) => !v)}>
        <span className="text-meta text-ink-3">{open ? '▾' : '▸'}</span>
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
              <div className="px-2.5 pt-1.5 text-meta font-bold tracking-wider text-ink-3">输入</div>
              <pre className="overflow-x-auto px-2.5 py-1.5 font-mono text-meta leading-relaxed text-ink-2">{call.text}</pre>
            </>
          )}
          {result?.text && (
            <>
              <div className="border-t border-dashed border-hairline px-2.5 pt-1.5 text-meta font-bold tracking-wider text-ink-3">输出</div>
              <pre className="max-h-64 overflow-auto px-2.5 py-1.5 font-mono text-meta leading-relaxed text-ink-2">{result.text}</pre>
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
  note,
  onAdopt,
  onRewrite,
  onDrop,
}: {
  intent: Intent
  adopted: boolean
  /** 确认后的回执：已派发，或没起跑的原因。 */
  note: string
  onAdopt: () => void
  onRewrite: () => void
  onDrop: () => void
}) {
  return (
    <div className={`mt-2 max-w-[min(72ch,86%)] overflow-hidden rounded-[10px] border ${adopted ? 'border-success' : 'border-ai'} bg-card`}>
      <div className={`flex items-center gap-2 px-3 py-1.5 text-meta ${adopted ? 'bg-success/10' : 'bg-ai/10'}`}>
        <span className={`font-bold tracking-wide ${adopted ? 'text-success' : 'text-ai'}`}>
          {adopted ? '意图建议 · 已确认' : '意图建议 · 待确认'}
        </span>
        <span className="ml-auto font-mono text-meta text-ink-3">{intent.id}</span>
      </div>
      <div className="px-3 pb-1.5 pt-2.5">
        <div className="text-body font-semibold text-ink-1">{intent.title}</div>
        {intent.description && (
          <div className="mt-1 text-ui text-ink-2">
            <MiniMarkdown text={intent.description} />
          </div>
        )}
      </div>
      {adopted ? (
        <div className="flex items-center gap-1.5 px-3 pb-2.5 text-caption text-success">
          <Check className="size-3 shrink-0" aria-hidden="true" />
          <span>
            {note}
            {intent.adopted_by ? ` · ${intent.adopted_by}` : ''}
          </span>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2 px-3 pb-2.5 pt-1">
          <button className="rounded-md bg-primary-solid px-3.5 py-1 text-caption font-semibold text-primary-foreground hover:opacity-90" onClick={onAdopt}>
            确认并派发
          </button>
          <button className="rounded-md border border-[var(--border)] bg-surface-2 px-3 py-1 text-caption font-semibold text-ink-1" onClick={onRewrite}>
            改写
          </button>
          <button className="rounded-md border border-[var(--border)] bg-surface-2 px-3 py-1 text-caption font-semibold text-ink-1" onClick={onDrop}>
            放弃
          </button>
        </div>
      )}
    </div>
  )
}

function Composer({
  enabled,
  placeholder = '执行会话只读',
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
  /** 禁用时的占位文字：意图选中态与执行会话各有一句。 */
  placeholder?: string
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
            {mentionIntents.length === 0 && <div className="px-3 pb-2 text-caption text-ink-3">还没有任何意图</div>}
            {mentionIntents.map((it) => (
              <button
                key={it.id}
                className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-surface-2"
                onClick={() => onPickMention(it.id)}
              >
                <span className="flex-none font-mono text-meta text-ink-3">{it.id}</span>
                <span className="min-w-0 flex-1 truncate text-ui text-ink-1">{it.title}</span>
                <span className="flex-none text-meta text-ink-3">{it.status}</span>
              </button>
            ))}
          </div>
          <button
            className="w-full border-t border-hairline py-1.5 text-meta text-ink-3 hover:text-ink-1"
            onClick={onCloseMentions}
          >
            取消
          </button>
        </div>
      )}
      {error && <div className="mb-1.5 rounded-md bg-destructive/10 px-3 py-1.5 text-caption text-destructive">{error}</div>}
      {attached.length > 0 && (
        <div className="mb-2 flex flex-wrap gap-1.5">
          {attached.map((f, i) => (
            <span key={f.path} className="inline-flex max-w-[min(280px,100%)] items-center gap-1.5 rounded-full border border-[var(--border)] bg-surface-2 px-2.5 py-0.5 text-meta text-ink-2">
              {isImageAttachment(f.mime) && thumbs[f.path] && (
                <img src={thumbs[f.path]} alt="" aria-hidden="true" className="h-6 w-6 flex-none rounded object-cover" />
              )}
              <span className="truncate">{f.name ?? f.path}</span>
              <span className="flex-none font-mono text-meta text-ink-3">{f.bytes ? `${Math.round(f.bytes / 1024)}KB` : ''}</span>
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
          placeholder={enabled ? '向commander描述下一步…' : placeholder}
          onChange={(e) => onText(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) {
              e.preventDefault()
              onSend()
            }
          }}
          className="block w-full resize-none rounded-t-lg bg-transparent px-3.5 pb-2 pt-2.5 text-body leading-relaxed text-ink-1 outline-none disabled:opacity-60"
        />
        <div className="flex min-h-[30px] items-center gap-1 px-1.5 pb-1.5">
          <button
            className="flex h-7 w-7 items-center justify-center rounded-md font-mono text-h4 font-bold text-ink-3 hover:bg-surface-3 hover:text-ink-1 disabled:opacity-40"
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
            className="ml-auto rounded-lg bg-primary-solid px-4 py-1.5 text-ui font-semibold tracking-wide text-primary-foreground hover:opacity-90 disabled:opacity-45"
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
