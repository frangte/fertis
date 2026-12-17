import { describe, expect, it } from 'vitest'
import type { PreviewJob } from './api/types'
import { dateRange, defaultValidity, groupJobs, isoWeekday, previewRange, runTimes, spacing, weekRange } from './scheduleWizard'

describe('runTimes', () => {
  it('lists every start like the server, rounded to the minute', () => {
    expect(runTimes('06:00', '16:00', 5)).toEqual(['06:00', '08:30', '11:00', '13:30', '16:00'])
    expect(runTimes('06:00', '07:00', 4)).toEqual(['06:00', '06:20', '06:40', '07:00'])
    expect(runTimes('06:00', '06:05', 3)).toEqual(['06:00', '06:03', '06:05']) // 2.5 rounds half up, as (2·span·i+n)/(2n)
  })
  it('is one start for a single run, and empty for a bad span', () => {
    expect(runTimes('06:00:00', null, 1)).toEqual(['06:00'])
    expect(runTimes('16:00', '06:00', 3)).toEqual([])
    expect(runTimes('06:00', null, 3)).toEqual([])
  })
})


const job = (id: string, gh: number, start: string, draft = true) => ({ id, greenhouse_id: gh, start_at: start, draft }) as unknown as PreviewJob

describe('spacing', () => {
  it('splits start..end evenly', () => {
    expect(spacing('06:00', '16:00', 5)).toEqual({ h: 2, m: 30 })
    expect(spacing('06:00', '07:00', 4)).toEqual({ h: 0, m: 20 })
  })
  it('is null without a valid span', () => {
    expect(spacing('06:00', null, 5)).toBeNull()
    expect(spacing('06:00', '16:00', 1)).toBeNull()
    expect(spacing('16:00', '06:00', 3)).toBeNull()
  })
})

describe('previewRange', () => {
  const now = new Date(2026, 11, 16, 9, 30)
  it('starts at now when valid_from is past, ends the day after valid_to', () => {
    const r = previewRange('2026-12-10', '2026-12-20', now)
    expect(new Date(r.from)).toEqual(now)
    expect(new Date(r.to)).toEqual(new Date(2026, 11, 21))
  })
  it('starts at a future valid_from and caps at 14 days', () => {
    const r = previewRange('2026-12-20', '2027-03-01', now)
    expect(new Date(r.from)).toEqual(new Date(2026, 11, 20))
    expect(new Date(r.to)).toEqual(new Date(2027, 0, 3))
  })
  it('defaults to 7 days without valid_to; never empty', () => {
    expect(new Date(previewRange(null, null, now).to)).toEqual(new Date(2026, 11, 23, 9, 30))
    const r = previewRange(null, '2026-12-01', now)
    expect(Date.parse(r.to)).toBeGreaterThan(Date.parse(r.from))
  })
})

it('defaultValidity is today and +7 days (local)', () => {
  expect(defaultValidity(new Date(2026, 11, 28, 23, 0))).toEqual({ valid_from: '2026-12-28', valid_to: '2027-01-04' })
})

it('dateRange lists local dates', () => {
  expect(dateRange(new Date(2026, 11, 16, 9).toISOString(), new Date(2026, 11, 18).toISOString())).toEqual(['2026-12-16', '2026-12-17'])
})

it('isoWeekday', () => { expect(isoWeekday('2026-12-14')).toBe(1); expect(isoWeekday('2026-12-20')).toBe(7) })

it('groupJobs groups by greenhouse then date, sorted; draftOnly drops saved jobs', () => {
  const items = [
    job('b', 2, new Date(2026, 11, 16, 8).toISOString()),
    job('a', 2, new Date(2026, 11, 16, 6).toISOString()),
    job('c', 1, new Date(2026, 11, 17, 6).toISOString()),
    job('x', 1, new Date(2026, 11, 17, 7).toISOString(), false),
  ]
  const g = groupJobs(items, true)
  expect(g.get(2)!.get('2026-12-16')!.map((j) => j.id)).toEqual(['a', 'b'])
  expect(g.get(1)!.get('2026-12-17')!.map((j) => j.id)).toEqual(['c'])
  expect(groupJobs(items).get(1)!.get('2026-12-17')!.map((j) => j.id)).toEqual(['c', 'x'])
})

it('weekRange is today 00:00 → 7 days later, local', () => {
  const w = weekRange(new Date(2026, 11, 16, 15, 30))
  expect(dateRange(w.from, w.to)).toEqual(['2026-12-16', '2026-12-17', '2026-12-18', '2026-12-19', '2026-12-20', '2026-12-21', '2026-12-22'])
  expect(new Date(w.from).getHours()).toBe(0)
})
