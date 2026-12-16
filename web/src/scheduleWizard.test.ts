import { describe, expect, it } from 'vitest'
import type { PreviewJob } from './api/types'
import { dateRange, defaultValidity, groupDraft, isoWeekday, previewRange, spacing } from './scheduleWizard'

const job = (id: string, gh: number, start: string, draft = true) => ({ id, greenhouse_no: gh, start_at: start, draft }) as unknown as PreviewJob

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

it('groupDraft keeps only draft jobs, by greenhouse then date, sorted', () => {
  const g = groupDraft([
    job('b', 2, new Date(2026, 11, 16, 8).toISOString()),
    job('a', 2, new Date(2026, 11, 16, 6).toISOString()),
    job('c', 1, new Date(2026, 11, 17, 6).toISOString()),
    job('x', 1, new Date(2026, 11, 17, 7).toISOString(), false),
  ])
  expect(g.get(2)!.get('2026-12-16')!.map((j) => j.id)).toEqual(['a', 'b'])
  expect(g.get(1)!.get('2026-12-17')!.map((j) => j.id)).toEqual(['c'])
})
