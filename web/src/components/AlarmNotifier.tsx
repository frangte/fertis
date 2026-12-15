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
import { Icon } from './Icon'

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

  // An acked alarm's toast goes away at once. One card at a time; on phones it sits above the page, never over it.
  const active = toasts.filter((x) => openAlarms[x.alarm.id])
  const top = active.at(-1)
  if (!top) return null
  const { alarm } = top
  const close = () => setToasts([])
  return (
    <div className="mx-auto max-w-6xl px-4 pt-4 sm:fixed sm:bottom-4 sm:right-4 sm:z-30 sm:w-96 sm:p-0" aria-live="assertive">
      <div role="alert" className={`rounded-2xl border-l-4 p-3 shadow-lg ring-1 ring-slate-900/5 ${alarm.severity === 'critical' ? 'border-l-red-600 bg-red-50' : 'border-l-orange-500 bg-orange-50'}`}>
        <div className="flex items-start gap-2">
          <SeverityBadge severity={alarm.severity} />
          <div className="min-w-0 flex-1">
            <p className="font-semibold">{codeLabel(t, alarm.code)}</p>
            <p className="text-sm text-slate-500">{alarm.device_id} · {hm(alarm.raised_at)}</p>
          </div>
          <button className="-m-1 rounded-lg p-1 text-slate-400 hover:text-slate-700" aria-label={t('alarms.dismiss')} onClick={close}>
            <Icon name="close" className="h-5 w-5" />
          </button>
        </div>
        <Link to="/alarms" className={`mt-1 flex min-h-11 items-center justify-end gap-1 font-semibold sm:min-h-9 ${alarm.severity === 'critical' ? 'text-red-700' : 'text-orange-700'}`} onClick={close}>
          {active.length > 1 ? t('alarms.viewAll', { n: active.length }) : t('alarms.view')} →
        </Link>
      </div>
    </div>
  )
}
