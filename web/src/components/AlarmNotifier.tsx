import { useEffect, useRef, useState } from 'react'
import { Link } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Alarm } from '../api/types'
import { useLive } from '../live/store'
import { dueAlarms } from '../live/alarmRepeat'
import { codeLabel, hm } from '../format'
import { SeverityBadge } from './Badge'

let audio: AudioContext | null = null

/** Two short square-wave beeps; no audio asset needed. */
function beep() {
  try {
    audio ??= new AudioContext()
    void audio.resume()
    for (const start of [0, 0.25]) {
      const osc = audio.createOscillator(), gain = audio.createGain()
      osc.type = 'square'
      osc.frequency.value = 880
      gain.gain.value = 0.08
      osc.connect(gain).connect(audio.destination)
      osc.start(audio.currentTime + start)
      osc.stop(audio.currentTime + start + 0.15)
    }
  } catch { /* audio blocked until the user interacts with the page */ }
}

type Toast = { key: string; alarm: Alarm }
const TOAST_MS = 20_000
const MAX_VISIBLE = 3

/** Toast + sound for critical/high alarms, repeated every 5 minutes until acknowledged. */
export function AlarmNotifier() {
  const { t } = useTranslation()
  const setOpenAlarms = useLive((s) => s.setOpenAlarms)
  const openAlarms = useLive((s) => s.openAlarms)
  const seed = useQuery({ queryKey: ['alarms', 'notifier'], queryFn: () => api.alarms({ state: 'open' }) })
  useEffect(() => { if (seed.data) setOpenAlarms(seed.data.items) }, [seed.data, setOpenAlarms])

  const lastShown = useRef<Record<number, number>>({})
  const [toasts, setToasts] = useState<Toast[]>([])

  useEffect(() => {
    const check = () => {
      const now = Date.now()
      const due = dueAlarms(Object.values(useLive.getState().openAlarms), lastShown.current, now)
      if (!due.length) return
      for (const a of due) lastShown.current[a.id] = now
      beep()
      setToasts((ts) => [...ts.filter((x) => !due.some((a) => a.id === x.alarm.id)), ...due.map((a) => ({ key: `${a.id}-${now}`, alarm: a }))])
      setTimeout(() => setToasts((ts) => ts.filter((x) => !x.key.endsWith(`-${now}`))), TOAST_MS)
    }
    check()
    const id = setInterval(check, 5_000)
    return () => clearInterval(id)
  }, [openAlarms])

  // An acked alarm's toast goes away at once.
  const active = toasts.filter((x) => openAlarms[x.alarm.id])
  if (!active.length) return null
  const visible = active.slice(-MAX_VISIBLE), hidden = active.length - visible.length
  return (
    // Bottom-right (above the phone nav) so toasts never cover page actions; only the cards take clicks.
    <div className="pointer-events-none fixed inset-x-2 bottom-20 z-50 flex flex-col items-end gap-2 sm:bottom-4 sm:left-auto sm:right-4 sm:w-96" aria-live="assertive">
      {hidden > 0 && (
        <Link to="/alarms" className="pointer-events-auto rounded-full bg-red-600 px-3 py-1 text-xs font-semibold text-white shadow"
          onClick={() => setToasts([])}>{t('alarms.more', { n: hidden })}</Link>
      )}
      {visible.map(({ key, alarm }) => (
        <div key={key} role="alert"
          className={`pointer-events-auto w-full rounded-xl border-l-4 bg-white p-3 shadow-lg ${alarm.severity === 'critical' ? 'border-red-600' : 'border-orange-500'}`}>
          <div className="flex items-start gap-2">
            <SeverityBadge severity={alarm.severity} />
            <div className="min-w-0 flex-1">
              <p className="font-semibold">{codeLabel(t, alarm.code)}</p>
              <p className="text-xs text-slate-500">{alarm.device_id} · {hm(alarm.raised_at)}{alarm.latched ? ` · ${t('alarms.latched')}` : ''}</p>
            </div>
            <button className="text-slate-400 hover:text-slate-700" aria-label={t('alarms.dismiss')}
              onClick={() => setToasts((ts) => ts.filter((x) => x.key !== key))}>✕</button>
          </div>
          <Link to="/alarms" className="mt-2 inline-block text-sm font-medium text-emerald-700 hover:underline"
            onClick={() => setToasts((ts) => ts.filter((x) => x.key !== key))}>{t('alarms.view')} →</Link>
        </div>
      ))}
    </div>
  )
}
