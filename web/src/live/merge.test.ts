import { describe, expect, it } from 'vitest'
import { mergePoints, replayedRanges, WINDOW_MS, type Point } from './merge'

const pt = (t: number, seq?: number, replayed = false): Point => ({
  t, seq, pressure_bar: t, pressure2_bar: null, ec: null, ph: null, water_temp_c: null, replayed,
})
const now = 10 * WINDOW_MS

describe('mergePoints', () => {
  it('appends in order and dedupes by seq', () => {
    let b = mergePoints([], [pt(now - 3000, 1), pt(now - 2000, 2)], now)
    b = mergePoints(b, [pt(now - 2000, 2), pt(now - 1000, 3)], now)
    expect(b.map((p) => p.seq)).toEqual([1, 2, 3])
  })

  it('dedupes a WS point against a seeded REST point with the same timestamp', () => {
    let b = mergePoints([], [pt(now - 2000)], now) // REST seed, no seq
    b = mergePoints(b, [pt(now - 2000, 7)], now)
    expect(b).toHaveLength(1)
    expect(b[0].seq).toBe(7)
  })

  it('inserts replayed points in ts order', () => {
    let b = mergePoints([], [pt(now - 5000, 1), pt(now - 1000, 9)], now)
    b = mergePoints(b, [pt(now - 3000, 5, true), pt(now - 4000, 3, true)], now)
    expect(b.map((p) => p.seq)).toEqual([1, 3, 5, 9])
    expect(b[1].replayed).toBe(true)
  })

  it('trims points older than 15 minutes', () => {
    const b = mergePoints([pt(now - WINDOW_MS - 1, 1)], [pt(now - WINDOW_MS + 1, 2)], now)
    expect(b.map((p) => p.seq)).toEqual([2])
  })

  it('does not mutate the input buffer', () => {
    const a = [pt(now - 2000, 1)]
    mergePoints(a, [pt(now - 1000, 2)], now)
    expect(a).toHaveLength(1)
  })
})

describe('replayedRanges', () => {
  it('returns one range per run of replayed points, ending at the next live point', () => {
    const pts = [pt(1), pt(2, undefined, true), pt(3, undefined, true), pt(4), pt(5, undefined, true)]
    expect(replayedRanges(pts)).toEqual([[2, 4], [5, 5]])
  })
})
