import { useTranslation } from 'react-i18next'
import type { Cluster, LiveState } from '../api/types'
import { activeZone } from '../live/hooks'
import { codeLabel, dayHm } from '../format'

type Tone = 'run' | 'idle' | 'fault' | 'off'

export function tone(live?: LiveState): Tone {
  if (!live?.online) return 'off'
  if (live.fault || live.state === 'FAULT') return 'fault'
  return live.state && live.state !== 'IDLE' ? 'run' : 'idle'
}

const pill: Record<Tone, string> = {
  run: 'bg-emerald-100 text-emerald-800',
  idle: 'bg-slate-100 text-slate-700',
  fault: 'bg-red-600 text-white',
  off: 'bg-zinc-200 text-zinc-700',
}
/** Left edge colour of a cluster card: the same language as alarm cards. */
export const accent: Record<Tone, string> = { run: 'border-l-emerald-500', idle: 'border-l-slate-300', fault: 'border-l-red-600', off: 'border-l-zinc-300' }
const dot: Record<Tone, string> = { run: 'bg-emerald-500 animate-pulse', idle: 'bg-slate-400', fault: 'bg-white', off: 'bg-zinc-500' }

export function StatusPill({ live }: { live?: LiveState }) {
  const { t } = useTranslation()
  const k = tone(live)
  return <span className={`pill ${pill[k]}`}><span className={`h-2 w-2 rounded-full ${dot[k]}`} aria-hidden />{t(`status.${k}`)}</span>
}

/** One sentence a farmer can act on: what runs where, what broke, or since when it is silent. */
export function StatusLine({ live, cluster }: { live?: LiveState; cluster: Cluster }) {
  const { t } = useTranslation()
  const k = tone(live)
  if (k === 'off') return <p className="text-slate-500">{live?.last_seen ? t('status.lastSeen', { at: dayHm(live.last_seen) }) : t('status.neverSeen')}</p>
  if (k === 'fault') {
    return <p className="font-medium text-red-700">{codeLabel(t, live!.fault?.code)}{live!.fault?.message ? ` — ${live!.fault.message}` : ''}</p>
  }
  if (k === 'run') {
    const no = activeZone(live!.telemetry?.b8_relays)
    const gh = no ? cluster.greenhouses.find((g) => g.no === no)?.name ?? `#${no}` : null
    return <p className="font-medium text-emerald-800">{gh ? `${gh} · ` : ''}{t(`state.${live!.state}`, live!.state)}</p>
  }
  if (live?.mode === 'manual') return <p className="font-medium text-amber-700">{t('status.manual')}</p>
  return null
}
