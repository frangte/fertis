import { describe, expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import { alarmMessage, dayHm, noLeadingZeros } from './format'

const t = ((key: string, o?: { at?: string }) => `${key} ${o?.at}`) as unknown as TFunction

describe('alarmMessage', () => {
  it('turns the server offline message into local day and time', () => {
    const at = '2026-12-15T11:36:03+07:00'
    expect(alarmMessage(t, 'device_offline', `offline since ${at}`)).toBe(`alarms.offlineSince ${dayHm(at)}`)
  })
  it('passes other messages through', () => {
    expect(alarmMessage(t, 'device_offline', 'offline since yesterday')).toBe('offline since yesterday')
    expect(alarmMessage(t, 'job_interrupted', 'job interrupted by power_loss')).toBe('job interrupted by power_loss')
  })
})

describe('noLeadingZeros', () => {
  it('drops leading zeros only', () => {
    expect(['040', '007', '00', '0', '-05', '00.5', '0.5', '40', '100', ''].map(noLeadingZeros))
      .toEqual(['40', '7', '0', '0', '-5', '0.5', '0.5', '40', '100', ''])
  })
})
