import type { PreviewJob } from './api/types'

const DAY_MS = 86_400_000
const pad = (n: number) => String(n).padStart(2, '0')
const toMin = (hhmm: string) => { const [h, m] = hhmm.split(':').map(Number); return h * 60 + m }

/** Local calendar date as YYYY-MM-DD. */
export const ymd = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
/** Local YYYY-MM-DD of an RFC3339 instant. */
export const localDate = (iso: string) => ymd(new Date(iso))
const parseYmd = (s: string) => { const [y, m, d] = s.split('-').map(Number); return new Date(y, m - 1, d) } // local midnight
const addDays = (d: Date, n: number) => { const r = new Date(d); r.setDate(r.getDate() + n); return r } // DST-safe, unlike +n*DAY_MS

/** New schedules are valid today → today + 7 days. */
export const defaultValidity = (now = new Date()) => ({ valid_from: ymd(now), valid_to: ymd(addDays(now, 7)) })

/** Gap between consecutive runs; null when runs < 2 or the end is not after the start. */
export function spacing(start: string, end: string | null, runs: number): { h: number; m: number } | null {
  if (runs < 2 || !end || toMin(end) <= toMin(start)) return null
  const mins = Math.round((toMin(end) - toMin(start)) / (runs - 1))
  return { h: Math.floor(mins / 60), m: mins % 60 }
}

/** A day's run starts (HH:MM), like the server's RunStarts: start..end evenly, both included, rounded to the minute. [] when end is not after start. */
export function runTimes(start: string, end: string | null, runs: number): string[] {
  const s = toMin(start)
  if (runs <= 1) return [`${pad(Math.floor(s / 60))}:${pad(s % 60)}`]
  if (!end || toMin(end) <= s) return []
  const span = toMin(end) - s, n = runs - 1
  return Array.from({ length: runs }, (_, i) => {
    const m = s + Math.floor((2 * span * i + n) / (2 * n))
    return `${pad(Math.floor(m / 60))}:${pad(m % 60)}`
  })
}

/** Preview window: max(valid_from 00:00, now) → min(valid_to + 1 day, from + 14 d); no valid_to = from + 7 d. */
export function previewRange(validFrom: string | null, validTo: string | null, now = new Date()) {
  const from = validFrom && parseYmd(validFrom) > now ? parseYmd(validFrom) : now
  const cap = addDays(from, 14)
  let to = validTo ? addDays(parseYmd(validTo), 1) : addDays(from, 7)
  if (to > cap) to = cap
  if (to <= from) to = new Date(from.getTime() + DAY_MS) // expired draft: still ask for a valid range
  return { from: from.toISOString(), to: to.toISOString() }
}

/** Local dates (YYYY-MM-DD) from `from` up to but excluding `to`. */
export function dateRange(fromIso: string, toIso: string): string[] {
  const out: string[] = []
  const end = Date.parse(toIso)
  for (let d = parseYmd(localDate(fromIso)); d.getTime() < end; d = addDays(d, 1)) out.push(ymd(d))
  return out
}

/** Calendar week: today 00:00 local → 7 days later; past: the 7 days ending with today. */
export function weekRange(now = new Date(), past = false) {
  const from = addDays(parseYmd(ymd(now)), past ? -6 : 0)
  return { from: from.toISOString(), to: addDays(from, 7).toISOString() }
}

/** Jobs grouped greenhouse id → date → jobs sorted by start; draftOnly keeps just the draft's own occurrences. */
export function groupJobs(items: PreviewJob[], draftOnly = false): Map<number, Map<string, PreviewJob[]>> {
  const out = new Map<number, Map<string, PreviewJob[]>>()
  for (const j of [...items].filter((x) => !draftOnly || x.draft).sort((a, b) => Date.parse(a.start_at) - Date.parse(b.start_at))) { // stored and planned jobs may carry different UTC offsets
    const byDate = out.get(j.greenhouse_id) ?? new Map<string, PreviewJob[]>()
    const k = localDate(j.start_at)
    byDate.set(k, [...(byDate.get(k) ?? []), j])
    out.set(j.greenhouse_id, byDate)
  }
  return out
}

export const notOver = (j: PreviewJob) => j.state === 'planned' || j.state === 'synced' || j.state === 'running'

/** A schedule's next run day (first day with a run not over yet): each run's planned start, then greenhouse id → job. */
export function nextRunDay(items: PreviewJob[], scheduleId: number) {
  const mine = items.filter((j) => j.schedule_id === scheduleId)
  const next = mine.find(notOver)
  if (!next) return null
  const date = localDate(next.planned_start_at)
  const runs = new Map<number, { at: string; byGh: Map<number, PreviewJob> }>() // keyed by instant: offsets may differ
  for (const j of mine) {
    if (localDate(j.planned_start_at) !== date) continue
    const k = Date.parse(j.planned_start_at)
    const r = runs.get(k) ?? { at: j.planned_start_at, byGh: new Map() }
    runs.set(k, r)
    r.byGh.set(j.greenhouse_id, j)
  }
  return { date, runs: [...runs].sort(([a], [b]) => a - b).map(([, r]) => r) }
}

/** ISO weekday 1=Mon..7=Sun of a YYYY-MM-DD. */
export const isoWeekday = (date: string) => (parseYmd(date).getDay() + 6) % 7 + 1
