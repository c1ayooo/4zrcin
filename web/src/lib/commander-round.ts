// One commander decision round as the conversation shows it while it runs.
//
// The round is a run with Purpose "commander". Its journal carries the model's
// text as it is generated (message_delta events: Role "reasoning" for the
// reasoning content, "assistant" for what the model is writing), its actions
// (http calls, artifacts) and the messages it sends. This folds those events
// into what the thread renders; it judges nothing — a streamed paragraph is
// what the model typed, not a conclusion, and a reply is only a message the
// commander actually sent to the operator.
import type { Event, Run } from '@/lib/types'

export interface RoundView {
  /** Reasoning content per turn, in order. */
  reasoning: string[]
  /** Text the model wrote, per turn. */
  text: string[]
  /** The latest thing the round did, in the journal's own words. */
  lastAction: string
  actions: number
  /** True once the round sent a message to the operator. */
  replied: boolean
  /** How much has streamed so far; the page follows it like a growing journal. */
  chars: number
}

const EMPTY: RoundView = { reasoning: [], text: [], lastAction: '', actions: 0, replied: false, chars: 0 }

export function foldRound(events: readonly Event[]): RoundView {
  const turns = new Map<string, { reasoning: string; text: string }>()
  const view: RoundView = { ...EMPTY, reasoning: [], text: [] }
  const lastAction: string[] = []
  for (const ev of events) {
    const turnOf = () => {
      const key = ev.turn_id ?? ''
      let turn = turns.get(key)
      if (!turn) {
        turn = { reasoning: '', text: '' }
        turns.set(key, turn)
      }
      return turn
    }
    switch (ev.kind) {
      case 'message_delta': {
        const turn = turnOf()
        if (ev.role === 'reasoning') turn.reasoning += ev.text ?? ''
        else if (ev.role === 'assistant') turn.text += ev.text ?? ''
        break
      }
      case 'http':
        view.actions += 1
        lastAction.push(ev.text ?? '')
        break
      case 'collab_message':
        view.actions += 1
        lastAction.push(`发消息给 ${(ev as { to?: string }).to ?? ''}`)
        if ((ev as { to?: string }).to === 'operator') view.replied = true
        break
      default:
        break
    }
  }
  for (const turn of turns.values()) {
    if (turn.reasoning) view.reasoning.push(turn.reasoning)
    if (turn.text) view.text.push(turn.text)
    view.chars += turn.reasoning.length + turn.text.length
  }
  // The most recent non-empty action line: the journal's own text, never a guess.
  view.lastAction = lastAction.filter((line) => line.trim()).at(-1) ?? ''
  return view
}

/** Where the round sits in the thread: before the first message written after it started. */
export function roundIndex(createdAt: readonly (string | undefined)[], startedAt: string): number {
  const start = Date.parse(startedAt)
  if (!Number.isFinite(start)) return createdAt.length
  const index = createdAt.findIndex((at) => at && Date.parse(at) >= start)
  return index < 0 ? createdAt.length : index
}

/** The latest round of one purpose by start time, or null when none ran.
 *  对话车道（4z）：会话页的对话只承接 purpose=commander-chat 的对话轮——决策轮
 *  （purpose=commander）不再进对话，它经收件箱注入看到消息原文。 */
export function latestRoundOf(runs: readonly Run[], purpose: string): Run | null {
  let latest: Run | null = null
  for (const run of runs) {
    if (run.purpose !== purpose) continue
    if (!latest || Date.parse(run.started_at) > Date.parse(latest.started_at)) latest = run
  }
  return latest
}
