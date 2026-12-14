import type { StatusKind } from '@cyber/ui'
import { PHASE_LABEL, isPhaseActive, phaseOf } from './decider.ts'
import type { FleetProject } from './types'

/** The project card's status cell, decided from the whole project. */
export interface FleetProjectState {
  status: StatusKind
  label: string
  /** Running runs, every purpose included (commander, intent, report, review). */
  runs: number
  /** Running intents: a subset of `runs`, and the count the 在跑 metric uses. */
  tasks: number
}

/** Only the three fields the state reads, so the overview's board can use the
 * same rule without pretending to be a fleet project. */
export interface ProjectRunState {
  decider?: FleetProject['decider']
  runs?: { running?: number }
  running?: readonly unknown[]
}

/**
 * The card's status answers "is anything in this project still running", not
 * "what is the commander doing". Reading only the commander phase marked a
 * project 待命 while its executor runs were live, because the commander idles
 * between rounds by design.
 *
 * Order: an operator pause is the explicit state; then any live run (the
 * commander's own phase label is more specific than a number, so it wins while
 * active); then a disabled/unloaded decider; idle last.
 */
export function fleetProjectState(project: ProjectRunState): FleetProjectState {
  const phase = phaseOf(project.decider)
  const runs = project.runs?.running ?? 0
  const tasks = project.running?.length ?? 0
  const live = Math.max(runs, tasks)

  if (phase === 'paused') {
    return { status: 'warning', label: PHASE_LABEL.paused, runs, tasks }
  }
  if (live > 0) {
    return {
      status: 'running',
      label: isPhaseActive(phase) ? (PHASE_LABEL[phase] ?? phase) : `在跑 ${live}`,
      runs,
      tasks,
    }
  }
  if (phase === 'blocked') {
    return { status: 'error', label: PHASE_LABEL.blocked, runs, tasks }
  }
  if (phase === 'loading') {
    return { status: 'pending', label: PHASE_LABEL.loading, runs, tasks }
  }
  // An active phase without a run row is possible between the decider's own
  // model calls and the executor spawn; show the phase, not 0.
  if (isPhaseActive(phase)) {
    return { status: 'running', label: PHASE_LABEL[phase] ?? phase, runs, tasks }
  }
  return { status: 'idle', label: PHASE_LABEL.idle ?? '空闲', runs, tasks }
}
