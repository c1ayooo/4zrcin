import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { ChevronDown, ChevronRight } from 'lucide-react'
import { api, ApiError } from '@/lib/api'
import { useConsoleLocation, usePoll } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { useSessionState } from '@/lib/session-state'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { DoneProvenanceCard } from '@/components/DoneProvenanceCard'
import { Page } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { OperatorWaitCard } from '@/components/OperatorWaitCard'
import { runOutcomeMark } from '@/lib/kalman'
import { PHASE_LABEL, phaseOf } from '@/lib/decider'
import { summarizeIntentFacts, type IntentFactsSummary } from '@/lib/intent-detail'
import type { BoardResponse, Event, Run } from '@/lib/types'
import { CommanderConversation, ConversationStreamStatus } from './CommanderConversation'
import { CommanderComposer } from './CommanderComposer'
import { useIOAStream } from '@/lib/ioa-stream'
import { latestRoundOf } from '@/lib/commander-round'
import type { ConversationMessage } from '@/lib/commander-conversation'
import { CommanderThreadEntry } from './CommanderThreadEntry'
import { SharedScene } from './SharedScene'
import { fmtTokens } from '@/lib/overview-insights'
import {
  buildIntentGroups,
  findIntent,
  findRun,
  groupGroups,
  GROUP_LABEL,
  GROUP_ORDER,
  groupOfIntent,
  operatorWaitOf,
  runDuration,
  runForSession,
  type GroupKey,
  type IntentGroup,
} from './model'
import { buildSummaryProcess } from './process'
import { ProcessView } from './ProcessView'
import { SideQuestionsEntry, SideQuestionsPanel } from './SideQuestions'
import { NEAR_BOTTOM_PX, fromBottom, nextPinned, type ScrollSample } from './scroll-follow.ts'
import { useRunEventsStream } from './stream'

// ---------------------------------------------------------------------------
// ConsoleView — the runs panel as one conversation surface (docs/04 M2).
//
// Left column: the shared scene plus one group per intent. Right column of an
// exec session: the process view — the conclusion panel on top, the intent's
// declared facts, one row per model round-trip with the full trail on expand,
// the collapsed event stream at the bottom.
//
// The commander card in the left column is the one place on this page where
// the operator writes: it opens the operator's conversation with the commander
// (the project's IOA projection, `CommanderConversation`) with the shared
// composer under it, its recipient fixed to the commander. Everything else on
// the page is read-only; intents are composed through their own dialogs.
// ---------------------------------------------------------------------------

type Selection =
  | { kind: 'shared' }
  | { kind: 'commander' }
  | { kind: 'exec'; runID: string }
  | { kind: 'intent'; intentID: string }

export function ConsoleView({
  projectID,
  participantID,
  board,
  onBoardReload,
  onOpenFact,
}: {
  /** The project whose messages the commander conversation marks as shown. */
  projectID?: string
  participantID?: string
  /** 外壳统一轮询的 board；本页不再自拉 /api/board（一次轮询一个拥有者）。 */
  board?: BoardResponse
  onBoardReload?: () => void
  /** 应用内打开一条事实（图谱面的 ?fact=）；翻转清单等读面用。 */
  onOpenFact?: (factID: string) => void
}) {
  // 指挥官对话轮的开始由通信流的 commander_round 帧即时带回（run 行落账即推，
  // 见 lib/ioa-stream），前端据此立即重读 runs 并连上这一轮的事件流；不再有
  // 期待窗口轮询。平时 runs 仍是 5 秒轮询（board 轮询由外壳统一拥有）。
  const runs = usePoll(api.runs, 5000)
  const intents = usePoll(api.intents, 5000)
  const location = useConsoleLocation()

  // 发送成功：立即重读 board 与 runs 各一次（新消息本身也走发送成功即回显，
  // 见 CommanderComposer.onEcho）。轮次的开始不再靠这里轮询等。
  const expectRound = useCallback(() => {
    onBoardReload?.()
    void runs.reload()
  }, [onBoardReload, runs.reload])
  // 发送成功即回显：回执里的已发送行转成对话行，投影推来同一条后按消息 id
  // 交还（mergeConversationEcho 去重）。只增不清：重复的那条会在合并时被丢掉。
  const [echoedMessages, setEchoedMessages] = useState<ConversationMessage[]>([])

  // 默认落在共享现场：账本是全队共用的现场，先看前沿/活跃流/热事实再下钻到
  // 某个会话。选中态在会话里持久，操作员点过某条 run 后刷新保持原样。
  const [selected, setSelected] = useSessionState<Selection>('console.selection', { kind: 'shared' })
  // 窄容器（<@3xl）下会话列表是 disclosure：默认收起，点开看列表，选中即收。
  const [listOpen, setListOpen] = useState(false)
  // 刚回答过人工请求的意图：卡片撤下后留一行回执，换会话即清。
  const [answeredWait, setAnsweredWait] = useState('')

  const allRuns = runs.data ?? []
  const allIntents = intents.data ?? []
  const groups = useMemo(() => buildIntentGroups(allIntents, allRuns), [allIntents, allRuns])
  const grouped = useMemo(() => groupGroups(groups), [groups])
  // 完成溯源（board 的有界数组）：done 卡片上补「完成时落账的事实之后被更正
  // 或撤回」的计数——每次尝试怎么结束的在运行行上已有标记，那半个信号只有
  // 溯源能给；键缺席的意图不渲染。
  const provByID = useMemo(
    () => new Map((board?.done_provenance ?? []).map((p) => [p.intent_id, p])),
    [board],
  )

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
    } else if (participant === 'commander') {
      // The commander is a participant too: its id is the deep link to the
      // conversation with it (the unread alert and the graph dock use it).
      setSelected({ kind: 'commander' })
      appliedDeepLink.current = deepLinkKey
    } else if (participant) {
      // The IOA participant map is the only id space ?participant speaks; an
      // intent participant opens that intent's newest attempt, and anything
      // else falls back to the shared scene.
      const g = groups.find((x) => participant.includes(x.intent.id) || x.intent.id === participant)
      if (g?.runs.length) setSelected({ kind: 'exec', runID: g.runs[0].id })
      else setSelected({ kind: 'shared' })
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

  // ---- one active stream: the selected exec run, or the chat round ----
  // 意图选中态与共享现场不连任何 run 的事件流。
  const ioaStream = useIOAStream()
  // 对话车道（4z）：发给指挥官的会话消息不再唤醒决策轮，由 purpose=commander-chat
  // 的对话轮承接；决策轮唤醒的轮次不再进对话（消息原文经决策轮的收件箱注入
  // 到达，对话投影里也有完整历史）。
  const [pendingChatRunID, setPendingChatRunID] = useState('')
  const chatRun = useMemo(() => latestRoundOf(allRuns, 'commander-chat'), [allRuns])
  // commander_round 帧：一轮的 run 行已落账。只认对话轮的帧——决策轮的帧
  // 不把任何轮次接进对话。
  const consumedRoundRef = useRef(0)
  useEffect(() => {
    const frame = ioaStream.roundStarted
    if (!frame || frame.at === consumedRoundRef.current) return
    consumedRoundRef.current = frame.at
    if (frame.purpose !== 'commander-chat') return
    void runs.reload()
    setPendingChatRunID(frame.run_id)
  }, [ioaStream.roundStarted, runs.reload])
  // 进入指挥官对话而本地还不知道对话轮（刷新、换项目后回来）：问一次当前/
  // 最近对话轮，接上它的事件流。
  const knownChatRunID = pendingChatRunID || chatRun?.id || ''
  useEffect(() => {
    if (selected.kind !== 'commander' || knownChatRunID) return
    let alive = true
    void api
      .commanderChatRound()
      .then((round) => {
        if (alive && round?.run_id) setPendingChatRunID(round.run_id)
      })
      .catch(() => undefined)
    return () => {
      alive = false
    }
  }, [selected.kind, knownChatRunID])
  const activeStreamRunID =
    selected.kind === 'exec' ? selected.runID : selected.kind === 'commander' ? knownChatRunID || null : null
  // 两个流都读折叠模式：对话轮的回合行与过程视图的工具摘要都来自它。
  const { events: streamEvents, status: streamStatus } = useRunEventsStream(activeStreamRunID, { mode: 'summary' })
  const execEvents = streamEvents
  // 对话轮的 Run 行：runs 轮询里已有就用它；帧点名而轮询还没带到时，先用帧
  // 给的事实（id + 运行中）接流，状态词等轮询补齐，不编造其余字段。
  const chatRunShown =
    selected.kind === 'commander' && knownChatRunID
      ? chatRun?.id === knownChatRunID
        ? chatRun
        : { id: knownChatRunID, intent_id: '', node: '', purpose: 'commander-chat', status: 'running', started_at: new Date().toISOString() }
      : null
  const commanderRound = chatRunShown ? { run: chatRunShown as Run, events: streamEvents } : null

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
  // 运行完成落 done 的意图：读时溯源随意图读取带出（指挥官与操作员可见），
  // 同样只采用键与当前选中意图一致的那份。
  const provenance = useMemo(() => {
    const d = detail.data
    if (!d || d.intentID !== selectedIntentID || !d.detail) return null
    return d.detail.done_provenance ?? null
  }, [detail.data, selectedIntentID])

  // ---- 会话过滤与滚动跟随 ----
  const [sessionFilter, setSessionFilter] = useSessionState('console.search', '')
  // 左栏分组折叠（全部组可收可展），选择在本页持久。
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
  // Pinned growth has three sources: the journal (execEvents), the intent's
  // fact rows (factsSummary — the facts list sits above the step list and
  // grows when the executor registers new facts) and the commander
  // conversation, which reports how many messages are on screen.
  const [conversationLength, setConversationLength] = useState(0)
  const flowLength = selected.kind === 'commander' ? conversationLength : execEvents.length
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
  }, [flowLength, factsSummary, selected.kind, selected.kind === 'exec' ? selected.runID : 'intent', finishedExec])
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
  }, [selected.kind, selected.kind === 'exec' ? selected.runID : selected.kind === 'intent' ? selected.intentID : ''])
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
        <CommanderThreadEntry
          projectID={projectID}
          board={board}
          selected={selected.kind === 'commander'}
          onOpen={() => selectSession({ kind: 'commander' })}
        />
        {GROUP_ORDER.map((key) => {
          const list: IntentGroup[] = grouped[key]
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
                          {GROUP_LABEL[key]}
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
                        {(() => {
                          const changed = provByID.get(intent.id)?.changed?.length ?? 0
                          return changed > 0 ? (
                            <span
                              className="ml-auto flex-none text-meta font-semibold text-warning"
                              title="完成时落账的事实，之后被更正或撤回的条数"
                            >
                              溯源已变 {changed}
                            </span>
                          ) : null
                        })()}
                      </div>
                      {intentRuns.map((r) => {
                        // 每次尝试怎么结束的：列表行此前根本不显示运行状态，
                        // 「失败但有产出」在列表里无从看见。没有结算记录的
                        // 旧行退回状态词，不冒充产出判断。
                        const mark = runOutcomeMark(r)
                        return (
                          <button
                            key={r.id}
                            onClick={() => selectSession({ kind: 'exec', runID: r.id })}
                            className={`w-full rounded-md px-2.5 py-1.5 text-left transition-colors ${
                              selected.kind === 'exec' && selected.runID === r.id
                                ? 'bg-surface-3 zrcin-selected'
                                : 'hover:bg-surface-2'
                            }`}
                          >
                            <div className="flex min-w-0 items-baseline gap-1.5">
                              <span className="min-w-0 flex-1 truncate text-meta text-ink-2">
                                {r.id} · {fmtTokens(r.tokens ?? 0)} tok · {r.declared_facts ?? 0} 事实
                              </span>
                              {mark && <span className={`flex-none text-meta font-semibold ${mark.cls}`}>{mark.label}</span>}
                            </div>
                            <div className="truncate text-meta text-ink-3">
                              {r.model || r.provider || r.node} · {runDuration(r)} · 上下文 {runContextPct(r)}%
                            </div>
                          </button>
                        )
                      })}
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
  const events = execEvents

  // 过程视图（4z）：平铺行读折叠流——每个工具调用一行、连续推理并成一块；
  // 结论面板与事实清单保持原样。展开才经原文区间接口取详情。
  const process = useMemo(
    () => (selected.kind === 'exec' ? buildSummaryProcess(events) : null),
    [events, selected.kind],
  )
  // 旁路提问：桌面在右栏内开侧板，窄容器开抽屉；切换会话即收起。
  const [sideOpen, setSideOpen] = useState(false)
  useEffect(() => setSideOpen(false), [selected.kind === 'exec' ? selected.runID : ''])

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
                  <Chip>{`来源：${selectedIntent.created_by_participant_id ?? '操作员'}`}</Chip>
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
                <Chip>{`来源：${selectedIntent.created_by_participant_id ?? '操作员'}`}</Chip>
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
        {/* 完成溯源：意图因运行完成而落 done 时，完成时那次运行落账的事实与
            版本，之后被更正或撤回的带标记；键缺席（旧运行、判定完成）不渲染。 */}
        {provenance && <DoneProvenanceCard provenance={provenance} facts={detail.data?.detail?.facts} />}
      </section>
    ) : null

  // 意图选中态的正文：没有执行会话的意图，右栏只读展示。
  const sessionlessCard =
    selected.kind === 'intent' && sessionlessIntent ? (
      <section className="flex flex-col gap-2.5 px-5 pb-1 pt-3.5">
        <div className="overflow-hidden rounded-lg border border-hairline bg-card">
          <div className="flex flex-wrap items-center gap-1.5 px-3.5 py-2">
            <Chip>{`来源：${sessionlessIntent.created_by_participant_id ?? '操作员'}`}</Chip>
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

  // 旁路提问已随其后端一起退役：页头只留会话元信息与流状态。

  const headerMeta =
    selected.kind === 'shared'
      ? board
        ? `待领活 ${board.frontier?.length ?? 0} · 在跑 ${board.runs.running} · 热事实 ${board.hot_facts?.length ?? 0}`
        : '账本视角'
      : selected.kind === 'commander'
        ? board?.decider?.model ?? ''
        : selected.kind === 'exec' && selectedRun
        ? `${selectedRun.id} · ${selectedRun.model || selectedRun.provider || selectedRun.node} · ${fmtTokens(selectedRun.tokens ?? 0)} tok · 上下文 ${runContextPct(selectedRun)}% · ${selectedRun.declared_facts ?? 0} 事实`
        : selected.kind === 'intent' && sessionlessIntent
          ? GROUP_LABEL[groupOfIntent(sessionlessIntent)]
          : ''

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
              <h1 className="min-w-0 truncate text-h4 font-semibold text-ink-1">
                {selected.kind === 'shared'
                  ? '共享现场'
                  : selected.kind === 'commander'
                    ? '指挥官'
                    : selected.kind === 'exec'
                    ? selectedIntent?.title ?? selectedRun?.id ?? '执行会话'
                    : sessionlessIntent?.title ?? '意图'}
              </h1>
              {selected.kind === 'exec' && selectedRun && (
                <span
                  className={`shrink-0 whitespace-nowrap rounded-full px-2.5 py-0.5 text-meta font-semibold ${
                    selectedRun.status === 'running' ? 'bg-success/10 text-success' : 'bg-surface-3 text-ink-2'
                  }`}
                >
                  {selectedRun.status === 'running' ? '运行中' : selectedRun.status ?? ''}
                </span>
              )}
              {selected.kind === 'commander' && board && (
                <span className="shrink-0 whitespace-nowrap rounded-full bg-surface-3 px-2.5 py-0.5 text-meta font-semibold text-ink-2">
                  {PHASE_LABEL[phaseOf(board.decider)] ?? phaseOf(board.decider)}
                </span>
              )}
              {/* 没有执行会话的意图：页头状态标签用所在分组的状态标签。 */}
              {selected.kind === 'intent' && sessionlessIntent && (
                <span className="shrink-0 whitespace-nowrap rounded-full bg-surface-3 px-2.5 py-0.5 text-meta font-semibold text-ink-2">
                  {GROUP_LABEL[groupOfIntent(sessionlessIntent)]}
                </span>
              )}
              <span className="truncate text-meta text-ink-3">{headerMeta}</span>
              {selected.kind === 'commander' && <ConversationStreamStatus />}
              {selected.kind === 'exec' && streamStatus === 'live' && <span className="ml-auto whitespace-nowrap text-meta text-success">● SSE 已连接</span>}
              {selected.kind === 'exec' && streamStatus === 'closed' && <span className="ml-auto whitespace-nowrap text-meta text-ink-3">● 已结束</span>}
              {selected.kind === 'exec' && streamStatus === 'error' && <span className="ml-auto whitespace-nowrap text-meta text-destructive">● 流中断</span>}
              {selected.kind === 'exec' && selectedRun && (
                <SideQuestionsEntry
                  runID={selectedRun.id}
                  open={sideOpen}
                  onToggle={() => setSideOpen((v) => !v)}
                  className={streamStatus === 'idle' ? 'ml-auto' : ''}
                />
              )}
            </div>

          <div className="relative flex min-h-0 min-w-0 flex-1 flex-col @3xl:flex-row">
          <div ref={scrollRef} onScroll={onScroll} className="min-h-0 min-w-0 flex-1 overflow-y-auto">
            {selected.kind === 'shared' && (
              <SharedScene
                board={board}
                runs={allRuns}
                onOpenIntent={(id) => selectSession({ kind: 'intent', intentID: id })}
                onOpenRun={(runID) => selectSession({ kind: 'exec', runID })}
                onDispatch={(id) => void dispatchFrontier(id)}
                dispatchingID={dispatchingID}
                dispatchNote={dispatchNote}
                onOpenFact={onOpenFact}
              />
            )}
            {cards}
            {sessionlessCard}
            {selected.kind === 'commander' && (
              <CommanderConversation
                projectID={projectID}
                onCount={setConversationLength}
                round={commanderRound}
                echoed={echoedMessages}
                onOpenIntent={(intentID) => {
                  const group = groups.find((g) => g.intent.id === intentID)
                  if (group?.runs.length) selectSession({ kind: 'exec', runID: group.runs[0].id })
                  else if (group) selectSession({ kind: 'intent', intentID })
                }}
              />
            )}

            {selected.kind === 'commander' && (
              <CommanderComposer
                onSent={expectRound}
                // 回执确认即回显：对话车道的回执消息已经是线程行，直接收进
                // 回显清单；投影推来同一条后按事件 id 交还 durable 副本。
                onEcho={(message) => setEchoedMessages((prev) => [...prev, message])}
                onRoundStarted={(runID) => {
                  setPendingChatRunID(runID)
                  void runs.reload()
                }}
              />
            )}
            {selected.kind === 'exec' && process && selectedRun && (
              <ProcessView runID={selectedRun.id} process={process} run={selectedRun} facts={factsSummary} events={execEvents} running={selectedRun?.status === 'running'} />
            )}
          </div>

            {/* 旁路提问：桌面在右栏内开侧板；窄容器由面板自己开抽屉。 */}
            {selected.kind === 'exec' && selectedRun && sideOpen && (
              <SideQuestionsPanel runID={selectedRun.id} onClose={() => setSideOpen(false)} />
            )}

          {showJump && (selected.kind === 'commander' || selectedRun?.status === 'running') && (
            <button
              onClick={scrollToLatest}
              className="absolute bottom-3 right-6 z-10 rounded-full border border-[var(--border)] bg-card px-3.5 py-1 text-caption font-semibold text-ink-2 shadow-lg hover:border-primary hover:text-ink-1"
            >
              ↓ 回到最新
            </button>
          )}
          </div>
          </div>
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
    <span className="rounded-full border border-hairline bg-surface-2 px-2 py-px text-meta text-ink-2">{children}</span>
  )
}

function runContextPct(run: { context_tokens?: number; context_window?: number }): number {
  const window = run.context_window ?? 0
  if (window <= 0) return 0
  return Math.min(100, Math.round(((run.context_tokens ?? 0) / window) * 100))
}

function StatusDot({ group }: { group: GroupKey }) {
  const cls: Record<GroupKey, string> = {
    running: 'bg-success motion-safe:animate-pulse',
    operator: 'bg-warning',
    waiting: 'bg-warning',
    pending: 'bg-ink-3 opacity-50',
    stopped: 'bg-stopped',
    done: 'bg-success',
    parked: 'bg-warning',
  }
  return <span className={`h-2 w-2 flex-none rounded-full ${cls[group]}`} />
}
