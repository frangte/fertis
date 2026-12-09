import type { Alarm } from '../api/types'

export const REPEAT_MS = 5 * 60_000

/** Critical/high alarms ring (toast + sound) until acknowledged. */
export const isLoud = (a: Alarm) => (a.severity === 'critical' || a.severity === 'high') && !a.acked_at

/** Alarms to announce now: loud, and never announced or last announced at least repeatMs ago. */
export function dueAlarms(alarms: Alarm[], lastShown: Record<number, number>, now: number, repeatMs = REPEAT_MS): Alarm[] {
  return alarms.filter((a) => isLoud(a) && (lastShown[a.id] === undefined || now - lastShown[a.id] >= repeatMs))
}
