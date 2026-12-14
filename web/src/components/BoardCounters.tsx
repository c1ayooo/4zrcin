// 项目横幅里的账本计数（意图 / 事实 / 证据 / 在跑 / 快照节点）。
//
// 三种形态，同一份数字口径：
//   - `BoardSummary`：图谱页的收纳态。触发器只写「账本」，展开是逐行明细，
//     形式与同一行的 tokens 用量一致——窄窗口也不隐藏、不缩字号。
//   - `BoardCounters` 平铺：xl 起的一行（意图 | 事实 | 证据 | 在跑）。
//   - `BoardCounters` 折叠：xl 以下只留最要紧的「在跑 N」，其余计数折进
//     下拉——触发器与面板复用 BoardSummary 那一套（同一个 `Disclosure`），
//     页头因此始终一行高。
//
// 分隔线是 1px 竖线（14px 高、两侧各 10px），不再用字符 `|`——字符随字体缩放，和真实
// 分隔线对不齐。数值一律等宽 tabular，行内小数点对齐。
//
// 面板内联定位，支持鼠标悬停、键盘聚焦和触屏点按。
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import type { BoardResponse } from '@/lib/types'
import { fmtInt } from '@/lib/format'

/** 状态线里的一条分隔线：1px 宽、14px 高、两侧各 10px。 */
export function MetaRule({ className = '' }: { className?: string }) {
  return <span className={`mx-2.5 h-3.5 w-px shrink-0 bg-hairline ${className}`} aria-hidden />
}

/** 与 tokens 触发器同一套尺寸与圆角：control − 12px 的小胶囊（xs 按钮同款），行内不超页头上限。 */
const TRIGGER =
  'group inline-flex h-[calc(var(--zrcin-control,36px)-12px)] shrink-0 items-center gap-1 whitespace-nowrap rounded-sm font-mono text-meta text-ink-3 outline-none transition-colors hover:text-ink focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-offset-2 focus-visible:ring-offset-background'

/** 一行明细：标签左、数值右（等宽，右对齐）。 */
function Row({
  label,
  value,
  tone,
  dot,
}: {
  label: string
  value: string
  tone?: string
  dot?: boolean
}) {
  return (
    <>
      <span className="flex items-center gap-1.5 text-ink-3">
        {dot && <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-primary" aria-hidden />}
        {label}
      </span>
      <span className={`text-right font-mono tabular-nums ${tone ?? 'text-ink-2'}`}>{value}</span>
    </>
  )
}

/**
 * 账本下拉的公共壳：`BoardSummary` 与折叠计数的展开面板共用同一套触发器样式、
 * 面板定位与展开路径。鼠标每次重新进入都能展开，即使上次用 Esc 或点外部收起。
 * Firefox 触屏点按可能漏送或重复发送 `click`，所以按下就开，随后 700ms 内的 click 忽略。
 */
function Disclosure({
  trigger,
  triggerTitle,
  triggerLabel,
  panel,
  label,
  wrapTestId,
  panelTestId,
  srNote,
  className = '',
  panelSide = 'left',
}: {
  trigger: ReactNode
  /** 悬停时浏览器原生气泡里的完整计数。 */
  triggerTitle: string
  /** 触发器的可访问名称；可见文字放不下语义时用它补全。 */
  triggerLabel?: string
  panel: ReactNode
  label: string
  wrapTestId: string
  panelTestId: string
  /** 收起时留给读屏与验收脚本的一行说明（面板隐藏后仍可读到）。 */
  srNote?: ReactNode
  className?: string
  /** 面板锚在触发器哪一侧：左（图谱页 meta 行，桌面右锚）或右（页头折叠
   *  计数——触发器贴近行尾，左锚会把 240px 面板伸出窄视口）。 */
  panelSide?: 'left' | 'right'
}) {
  const panelID = useId()
  const wrapRef = useRef<HTMLSpanElement>(null)
  // `open`：本轮被显式打开（触摸按下 / 鼠标点击 / 键盘回车）。
  // `suppressed`：本次悬停或聚焦已被主动收起。
  const [open, setOpen] = useState(false)
  const [hovering, setHovering] = useState(false)
  const [suppressed, setSuppressed] = useState(false)
  // 触屏上一次 tap 可能先来 pointerdown、再补一到两次 click。既然按下就开了，
  // 紧随其后的 click 一律忽略，不再取反——「箭头转了、面板一闪就没」就是这么来的。
  const touchAt = useRef(0)

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      setOpen(false)
      setSuppressed(true)
    }
    const onPointerDown = (event: PointerEvent) => {
      const wrap = wrapRef.current
      if (wrap && event.target instanceof Node && wrap.contains(event.target)) return
      setOpen(false)
      setSuppressed(true)
    }
    document.addEventListener('keydown', onKeyDown, true)
    document.addEventListener('pointerdown', onPointerDown, true)
    return () => {
      document.removeEventListener('keydown', onKeyDown, true)
      document.removeEventListener('pointerdown', onPointerDown, true)
    }
  }, [])

  const expanded = !suppressed && (open || hovering)
  const panelClass = suppressed
    ? 'pointer-events-none opacity-0'
    : expanded
      ? 'pointer-events-auto opacity-100'
      : 'pointer-events-none opacity-0 group-focus-within:pointer-events-auto group-focus-within:opacity-100'

  return (
    <span
      ref={wrapRef}
      className={`group relative inline-flex items-center ${className}`}
      onFocus={() => setSuppressed(false)}
      onPointerEnter={(event) => {
        if (event.pointerType !== 'mouse') return
        setHovering(true)
        setSuppressed(false)
      }}
      onPointerLeave={(event) => {
        if (event.pointerType === 'mouse') setHovering(false)
      }}
      data-testid={wrapTestId}
      data-suppressed={suppressed ? 'true' : undefined}
    >
      <button
        type="button"
        className={TRIGGER}
        aria-controls={panelID}
        aria-label={triggerLabel}
        // 面板是一段说明文字，不是对话框：读屏按 group 读，数值直接作为按钮的描述，
        // 不必先「进入」一个并不存在的对话框（旧写法 aria-haspopup="dialog" 会这么承诺）。
        aria-describedby={panelID}
        onPointerDown={(event) => {
          // 触摸：按下就开，不等 click（Firefox 的 tap 不一定送 click，送两次也常见）。
          if (event.pointerType !== 'touch') return
          touchAt.current = Date.now()
          setSuppressed(false)
          setOpen(true)
        }}
        onClick={() => {
          if (Date.now() - touchAt.current < 700) return
          setSuppressed(open)
          setOpen(!open)
        }}
        title={triggerTitle}
      >
        {trigger}
        <ChevronDown
          aria-hidden
          className={`h-3.5 w-3.5 text-ink-3 transition-transform motion-reduce:transition-none ${expanded ? 'rotate-180' : suppressed ? '' : 'group-focus-within:rotate-180'}`}
        />
      </button>
      <div
        id={panelID}
        role="group"
        aria-label={label}
        data-testid={panelTestId}
        className={`absolute ${panelSide === 'right' ? 'right-0' : 'left-0 lg:left-auto lg:right-0'} top-full z-30 w-60 rounded-lg border border-hairline bg-popover p-2.5 text-meta shadow-elevated transition-opacity motion-reduce:transition-none ${panelClass}`}
      >
        {panel}
      </div>
      {srNote && <span className="sr-only">{srNote}</span>}
    </span>
  )
}

/**
 * 收纳态：触发器只写一个名词 `账本 ▾`，不留数字；展开是全部五项（意图、事实、
 * 证据、在跑、快照已载）。收起的数字放在触发器的 title 里，悬停即可读到。
 * 收起时留一份 sr-only「快照已载 …」：验收脚本与读屏都按这四个字找这条状态。
 */
export function BoardSummary({
  board,
  running,
  loadedNodes,
  totalNodes,
}: {
  board?: BoardResponse
  running: number
  loadedNodes?: number
  totalNodes: number
}) {
  const snapshot = loadedNodes === undefined ? '节点数未读全' : `${loadedNodes}/${totalNodes} 节点`
  return (
    <Disclosure
      wrapTestId="board-counts"
      panelTestId="board-counts-panel"
      triggerTitle={`账本计数：意图 ${fmtInt(board?.intents.total)} · 事实 ${fmtInt(board?.facts.total)}；点开看证据、在跑与快照节点`}
      label="账本计数"
      trigger={<span>账本</span>}
      srNote={['快照已载 ', snapshot]}
      panel={
        <div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
          <Row label="意图" value={fmtInt(board?.intents.total)} />
          <Row label="事实" value={fmtInt(board?.facts.total)} />
          <Row label="证据" value={fmtInt(board?.evidence)} />
          <Row label="在跑" value={String(running)} dot={running > 0} tone={running > 0 ? 'text-signal-attention' : undefined} />
          <Row label="快照已载" value={snapshot} />
        </div>
      }
    />
  )
}

/** 平铺一行（xl 起）：标签 11px ink-3、数值等宽 tabular ink-2，标签与数值之间 6px。 */
export function BoardCounters({ board, running }: { board?: BoardResponse; running: number }) {
  return (
    <>
      {/* shrink-0：空间不够时先压 meta（让位顺序第一条），计数本身只在断点处
          折叠/展开，不被逐像素压扁（CJK 的 min-content 是单字，压扁会竖排撑高页头）。 */}
      <div data-testid="board-counters-full" className="hidden shrink-0 items-center text-meta leading-4 text-ink-3 xl:flex">
        <span className="inline-flex items-baseline gap-1.5">
          意图
          <b className="font-mono text-meta font-semibold tabular-nums text-ink-2">{fmtInt(board?.intents.total)}</b>
        </span>
        <MetaRule />
        <span className="inline-flex items-baseline gap-1.5">
          事实
          <b className="font-mono text-meta font-semibold tabular-nums text-ink-2">{fmtInt(board?.facts.total)}</b>
        </span>
        <MetaRule />
        <span className="inline-flex items-baseline gap-1.5">
          证据
          <b className="font-mono text-meta font-semibold tabular-nums text-ink-2">{fmtInt(board?.evidence)}</b>
        </span>
        <MetaRule />
        <span className="inline-flex items-baseline gap-1.5">
          在跑
          <b
            className={`font-mono text-meta font-semibold tabular-nums ${running > 0 ? 'text-signal-attention' : 'text-ink-2'}`}
          >
            {running}
          </b>
        </span>
      </div>
      {/* xl 以下：只留最要紧的「在跑 N」，其余三组折进下拉。页头一行高度的
          让位规则（UI DESIGN.md §4.2）：meta 整行先让、账本计数第二让——
          这里收的就是第二让，Page 不需要知道哪个页面带计数。 */}
      <Disclosure
        className="shrink-0 xl:hidden"
        panelSide="right"
        wrapTestId="board-counters-folded"
        panelTestId="board-counters-folded-panel"
        triggerLabel="账本计数"
        triggerTitle={`账本计数：在跑 ${running}；点开看意图、事实、证据`}
        label="账本计数"
        trigger={
          <>
            <span>在跑</span>
            <b
              className={`font-mono text-meta font-semibold tabular-nums ${running > 0 ? 'text-signal-attention' : 'text-ink-2'}`}
            >
              {running}
            </b>
          </>
        }
        panel={
          <div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5">
            <Row label="意图" value={fmtInt(board?.intents.total)} />
            <Row label="事实" value={fmtInt(board?.facts.total)} />
            <Row label="证据" value={fmtInt(board?.evidence)} />
            <Row label="在跑" value={String(running)} dot={running > 0} tone={running > 0 ? 'text-signal-attention' : undefined} />
          </div>
        }
      />
    </>
  )
}
