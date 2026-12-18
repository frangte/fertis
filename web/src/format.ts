import type { TFunction } from 'i18next'

/** "040" → "40", "-05" → "-5", "00.5" → "0.5"; anything else unchanged. */
export const noLeadingZeros = (s: string) => s.replace(/^(-?)0+(?=\d)/, '$1')

export const num = (v: number | null | undefined, digits = 2) => (v == null ? '—' : v.toFixed(digits))

export const ms = (v: number | null | undefined) =>
  v == null ? '—' : v < 1000 ? `${Math.max(0, Math.round(v))} ms` : `${(v / 1000).toFixed(1)} s`

const pad = (n: number) => String(n).padStart(2, '0')

/** "06:05" in browser-local time. */
export const hm = (iso: string | null | undefined) => {
  if (!iso) return '—'
  const d = new Date(iso)
  return `${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/** "10/12 06:05" in browser-local time. */
export const dayHm = (iso: string | null | undefined) => {
  if (!iso) return '—'
  const d = new Date(iso)
  return `${pad(d.getDate())}/${pad(d.getMonth() + 1)} ${hm(iso)}`
}

export const dateTime = (iso: string | null | undefined) => (iso ? new Date(iso).toLocaleString('vi-VN') : '—')

/** "4 phút 05 giây"-style compact duration: "4:05" or "1:02:03". */
export const duration = (fromIso: string | null, toIso: string | null) => {
  if (!fromIso || !toIso) return '—'
  const s = Math.max(0, Math.round((Date.parse(toIso) - Date.parse(fromIso)) / 1000))
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60
  return h ? `${h}:${pad(m)}:${pad(sec)}` : `${m}:${pad(sec)}`
}

/** Vietnamese label for an alarm code, ack reject reason or job fault code; falls back to the raw code. */
export const codeLabel = (t: TFunction, code: string | null | undefined) => {
  if (!code) return '—'
  return t(`alarm.${code}`, { defaultValue: t(`reason.${code}`, { defaultValue: code }) })
}

/** An alarm's message for people. The server's device_offline rule (internal/server/alert) writes
 *  "offline since <RFC 3339>"; that becomes "Mất kết nối từ 15/12 11:36". Other messages pass through. */
export const alarmMessage = (t: TFunction, code: string, message: string) => {
  const since = code === 'device_offline' ? /^offline since (\S+)$/.exec(message)?.[1] : undefined
  return since && !Number.isNaN(Date.parse(since)) ? t('alarms.offlineSince', { at: dayHm(since) }) : message
}

/** A recipe's dosing pair; 0 = plain water (no pair opens). */
export const pairText = (t: TFunction, n: number) => (n === 0 ? t('recipes.water') : t('io.pair', { n }))

/** Vietnamese text for a failed REST call (ApiError code), falling back to the server message. */
export const errorText = (t: TFunction, e: Error) => {
  const code = (e as { code?: string }).code
  return t('common.error', { msg: code ? t(`apiError.${code}`, { defaultValue: e.message }) : e.message })
}
