import type { Circulation, Recipe } from './api/types'

export const toHM = (m: number) => `${String(Math.floor(m / 60)).padStart(2, '0')}:${String(m % 60).padStart(2, '0')}`

/** Minutes in the daily window [from, to); equal = all day; it may wrap midnight. */
export const windowMin = (from: number, to: number) => (from === to ? 1440 : (to - from + 1440) % 1440)

export type CircRow = { no: number; off: boolean; from: number; to: number; restS: number; perDay: number }

/**
 * Circulation per enabled greenhouse: its window, rest and about how many runs a day.
 * The greenhouses share one pump and take turns, so one greenhouse's cycle is at
 * least its run + rest and at least every circulating greenhouse's run back to back.
 */
export function circPlan(ci: Circulation, greenhouses: { no: number; enabled: boolean }[], recipe?: Recipe): CircRow[] {
  const runS = recipe ? recipe.pre_s + recipe.dose_s + recipe.flush_s + 30 : 0 // +30 s: valve, pressure rise, pump stop
  const rows = greenhouses.filter((g) => g.enabled).map((g) => {
    const o = ci.greenhouses?.find((x) => x.no === g.no)
    const w = o && !o.off ? o : ci
    return { no: g.no, off: !!o?.off, from: w.from_min, to: w.to_min, restS: w.rest_s, perDay: 0 }
  })
  const k = rows.filter((r) => !r.off).length
  for (const r of rows) {
    const cycle = Math.max(runS + r.restS, k * runS)
    if (!r.off && runS > 0) r.perDay = Math.ceil((windowMin(r.from, r.to) * 60) / cycle)
  }
  return rows
}
