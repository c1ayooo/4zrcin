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

/** The commander's latest round by start time, or null when it has run none. */
export function latestCommanderRound(runs: readonly Run[]): Run | null {
  let latest: Run | null = null
  for (const run of runs) {
    if (run.purpose !== 'commander') continue
    if (!latest || Date.parse(run.started_at) > Date.parse(latest.started_at)) latest = run
  }
  return latest
}

/**
 * Whether the thread should show a round: while it runs, or after it settled,
 * but only when it answers something the operator wrote — a round that started
 * before the last message (a heartbeat, a round someone else triggered) is not
 * a reply to it.
 */
export function roundAnswers(run: Run, thread: readonly { side: string; createdAt?: string }[]): boolean {
  if (!thread.some((message) => message.side === 'operator')) return false
  const last = thread.at(-1)?.createdAt
  return Date.parse(run.started_at) > (last ? Date.parse(last) : 0)
}
