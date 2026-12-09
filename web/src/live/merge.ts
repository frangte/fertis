import type { Telemetry, TelemetryPoint } from '../api/types'

export const WINDOW_MS = 15 * 60 * 1000

/** One chart point. t = device timestamp in ms. */
export interface Point {
  t: number
  seq?: number
  pressure_bar: number | null
  pressure2_bar: number | null
  ec: number | null
  ph: number | null
  water_temp_c: number | null
  replayed: boolean
}

export function toPoint(p: TelemetryPoint | Telemetry): Point {
  return {
    t: Date.parse(p.ts),
    seq: p.seq ?? undefined,
    pressure_bar: p.pressure_bar, pressure2_bar: p.pressure2_bar, ec: p.ec, ph: p.ph,
    water_temp_c: p.water_temp_c, replayed: !!p.replayed,
  }
}

/**
 * Merge incoming points into a ts-sorted buffer: drop duplicates (same seq, or same
 * device timestamp — REST seed points carry no seq), insert late/replayed points in
 * order, and trim everything older than WINDOW_MS before `now`. Returns a new array.
 */
export function mergePoints(buf: Point[], incoming: Point[], now: number): Point[] {
  const out = buf.slice()
  for (const p of incoming) {
    if (Number.isNaN(p.t)) continue
    const last = out[out.length - 1]
    if (!last || p.t > last.t) {
      if (p.seq === undefined || !out.some((q) => q.seq === p.seq)) out.push(p)
      continue
    }
    // binary search: first index with t >= p.t
    let lo = 0, hi = out.length
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (out[mid].t < p.t) lo = mid + 1
      else hi = mid
    }
    if (out[lo]?.t === p.t) {
      if (out[lo].seq === undefined && p.seq !== undefined) out[lo] = { ...out[lo], seq: p.seq }
      continue
    }
    if (p.seq !== undefined && out.some((q) => q.seq === p.seq)) continue
    out.splice(lo, 0, p)
  }
  const cutoff = now - WINDOW_MS
  let drop = 0
  while (drop < out.length && out[drop].t < cutoff) drop++
  return drop ? out.slice(drop) : out
}

/** [start, end] time ranges (ms) covered by consecutive replayed points, for shading. */
export function replayedRanges(points: Point[]): [number, number][] {
  const out: [number, number][] = []
  let start: number | null = null
  points.forEach((p, i) => {
    if (p.replayed && start === null) start = p.t
    const next = points[i + 1]
    if (start !== null && (!next || !next.replayed)) {
      out.push([start, next ? next.t : p.t]) // extend to the next live point so a 1-point gap is still visible
      start = null
    }
  })
  return out
}
