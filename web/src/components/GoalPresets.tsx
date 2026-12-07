import { useState } from 'react'
import { ListChecks } from 'lucide-react'
import { DisclosureCard } from '@cyber/ui'
import { GOAL_PRESETS, type GoalPreset } from '@/lib/goal-presets'

/**
 * An optional list of common goal shapes. Picking one fills 起点/终点 drafts; it
 * never submits, and the operator can keep editing the text afterwards. The list
 * is collapsed by default so the form stays a two-field form for people who
 * already know their goal.
 */
export function GoalPresets({
  onPick,
  disabled = false,
}: {
  onPick: (preset: GoalPreset) => void
  disabled?: boolean
}) {
  const [open, setOpen] = useState(false)
  return (
    <DisclosureCard
      className="border-hairline bg-surface-2/40"
      headerClassName="gap-1.5 px-2.5 py-2 text-[12px] font-medium text-ink-2 hover:bg-transparent hover:text-ink"
      header={
        <>
          <ListChecks className="h-3.5 w-3.5 shrink-0 text-ink-3" aria-hidden="true" />
          常用目标模板
          <span className="ml-auto flex items-center gap-1 font-normal text-ink-3">
            {open ? '收起' : `${GOAL_PRESETS.length} 个可选`}
          </span>
        </>
      }
      defaultExpanded={false}
      expanded={open}
      onToggle={setOpen}
      bodyClassName="border-t border-hairline"
    >
      {/* A preset is sample text, not an applied rule: nothing here takes
          effect until the operator picks one, and the fields stay editable. */}
      <p className="px-2.5 pb-0.5 pt-2 text-[11px] leading-4 text-ink-3">
        仅为示例文本，选中后才写入目标；写入后仍可改写，不选则不影响任何东西。
      </p>
      <div
        role="list"
        aria-label="常用目标模板"
        className="zrcin-scroll max-h-56 space-y-1 overflow-y-auto p-2 pt-1"
      >
        {GOAL_PRESETS.map((preset) => (
          <button
            key={preset.id}
            type="button"
            role="listitem"
            data-goal-preset={preset.id}
            disabled={disabled}
            onClick={() => onPick(preset)}
            title={`${preset.statement}\n\n达成时预期证据：${preset.evidence}`}
            className="block w-full rounded-md px-2 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-40"
          >
            <span className="block text-[12px] font-medium text-ink">{preset.label}</span>
            <span className="mt-0.5 line-clamp-2 block text-[11px] leading-4 text-ink-3">{preset.statement}</span>
          </button>
        ))}
      </div>
    </DisclosureCard>
  )
}
