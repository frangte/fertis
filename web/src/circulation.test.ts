import { describe, expect, it } from 'vitest'
import type { Recipe } from './api/types'
import { circPlan, toHM, windowMin } from './circulation'

const recipe = { pre_s: 60, dose_s: 240, flush_s: 60 } as Recipe // 6 min + 30 s a run

describe('circPlan', () => {
  it('counts runs a day per greenhouse', () => {
    const ci = { enabled: true, rest_s: 25 * 60, from_min: 360, to_min: 960, greenhouses: [{ no: 2, off: true, rest_s: 0, from_min: 0, to_min: 0 }] }
    const rows = circPlan(ci, [{ no: 1, enabled: true }, { no: 2, enabled: true }, { no: 3, enabled: false }], recipe)
    // 10 h window, cycle = 6.5 + 25 min = 31.5 min → 20 runs
    expect(rows).toEqual([
      { no: 1, off: false, from: 360, to: 960, restS: 1500, perDay: 20 },
      { no: 2, off: true, from: 360, to: 960, restS: 1500, perDay: 0 },
    ])
  })
  it('waits for the other greenhouses when the rest is shorter than their runs', () => {
    const ci = { enabled: true, rest_s: 60, from_min: 0, to_min: 0 }
    const gh = [1, 2, 3, 4, 5].map((no) => ({ no, enabled: true }))
    expect(circPlan(ci, gh, recipe)[0].perDay).toBe(Math.ceil(1440 / 32.5)) // 5 × 6.5 min
  })
})

describe('window', () => {
  it('handles all day and midnight wrap', () => {
    expect([windowMin(360, 960), windowMin(0, 0), windowMin(1320, 300)]).toEqual([600, 1440, 420])
    expect(toHM(965)).toBe('16:05')
  })
})
