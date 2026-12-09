import { describe, expect, it } from 'vitest'
import type { Alarm, PreviewJob } from '../api/types'
import { dueAlarms, REPEAT_MS } from './alarmRepeat'
import { warningText } from '../scheduleWarnings'

const alarm = (id: number, severity: Alarm['severity'], acked = false): Alarm => ({
  id, cluster_id: 1, device_id: 'sim-001', job_id: null, code: 'overpressure', severity, source: 'device', latched: true,
  message: '', raised_at: '2026-12-10T06:00:00Z', cleared_at: null, acked_at: acked ? '2026-12-10T06:01:00Z' : null, ack_note: '',
})

describe('dueAlarms', () => {
  const now = 1_000_000_000
  it('announces new critical/high alarms only', () => {
    const due = dueAlarms([alarm(1, 'critical'), alarm(2, 'high'), alarm(3, 'medium'), alarm(4, 'low')], {}, now)
    expect(due.map((a) => a.id)).toEqual([1, 2])
  })
  it('repeats every 5 minutes until acked', () => {
    const shown = { 1: now - REPEAT_MS + 1, 2: now - REPEAT_MS }
    expect(dueAlarms([alarm(1, 'critical'), alarm(2, 'critical')], shown, now).map((a) => a.id)).toEqual([2])
  })
  it('stops once acknowledged, even if the condition is still active', () => {
    expect(dueAlarms([alarm(1, 'critical', true)], {}, now)).toEqual([])
  })
})

describe('warningText', () => {
  const job = { id: 'j1', start_at: '2026-12-10T06:12:00+07:00', planned_start_at: '2026-12-10T06:00:00+07:00' } as PreviewJob
  const fmt = (iso: string) => iso.slice(11, 16)
  it('shows original → new time for a pump-limit shift', () => {
    expect(warningText({ job_id: 'j1', kind: 'shifted', message: 'x' }, job, 'Cụm 3 / Nhà 1', 2, fmt))
      .toEqual({ key: 'schedule.shifted', params: { who: 'Cụm 3 / Nhà 1', from: '06:00', to: '06:12', n: 2 } })
  })
  it('describes an overlap with its conflict', () => {
    expect(warningText({ job_id: 'j1', kind: 'overlap', message: '' }, { ...job, conflict: 'j0' }, 'A', 2, fmt))
      .toEqual({ key: 'schedule.overlap', params: { who: 'A', at: '06:12', detail: ' — j0' } })
  })
  it('falls back to the server message for an unknown job', () => {
    expect(warningText({ job_id: 'zz', kind: 'overlap', message: 'server says' }, undefined, '', 2, fmt)).toEqual({ raw: 'server says' })
  })
})
