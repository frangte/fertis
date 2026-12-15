import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Alarm, Severity } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { SeverityBadge } from '../components/Badge'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'
import { CmdOutcome } from '../components/CmdOutcome'
import { alarmMessage, codeLabel, dateTime, errorText } from '../format'
import { useSubscription } from '../live/ws'
import { useLive } from '../live/store'

const SEVERITIES: Severity[] = ['critical', 'high', 'medium', 'low']

export function Alarms() {
  const { t } = useTranslation()
  const { canWrite } = useMe()
  const qc = useQueryClient()
  const { farm } = useFarm()
  useSubscription(farm ? { farm_id: farm.id } : null) // alarm messages → refetch
  const [tab, setTab] = useState<'open' | 'closed'>('open')
  const [severity, setSeverity] = useState('')
  const ov = useQuery({ queryKey: ['overview', farm?.id], queryFn: () => api.overview(farm!.id), enabled: !!farm })
  const q = useQuery({ queryKey: ['alarms', tab, severity], queryFn: () => api.alarms({ state: tab, severity: severity || undefined }) })
  const [acking, setAcking] = useState<Alarm | null>(null)
  const [resetting, setResetting] = useState<number | null>(null)
  const reset = useMutation({ mutationFn: (clusterId: number) => api.resetFault(clusterId), onSettled: () => qc.invalidateQueries({ queryKey: ['alarms'] }) })

  const clusters = ov.data?.clusters ?? []
  const clusterName = (id: number | null) => (id == null ? '' : clusters.find((c) => c.cluster.id === id)?.cluster.name ?? `#${id}`)
  // Device-less/other-farm alarms stay visible (cluster_id null); other farms' clusters are hidden.
  const items = (q.data?.items ?? []).filter((a) => a.cluster_id == null || clusters.some((c) => c.cluster.id === a.cluster_id))
  const latchedClusters = new Set(clusters.filter((c) => c.live.fault).map((c) => c.cluster.id))

  return (
    <div className="space-y-4">
      <h1 className="text-xl font-bold">{t('alarms.title')}</h1>
      <FarmSelect />
      <div className="flex flex-wrap gap-2">
        <div role="tablist" className="flex flex-1 gap-1 rounded-xl bg-slate-200/60 p-1 sm:flex-none">
          {(['open', 'closed'] as const).map((k) => (
            <button key={k} role="tab" aria-selected={tab === k} onClick={() => setTab(k)}
              className={`min-h-9 flex-1 whitespace-nowrap rounded-lg px-3 ${tab === k ? 'bg-white font-semibold shadow-sm' : 'text-slate-600'}`}>{t(`alarms.${k}`)}</button>
          ))}
        </div>
        <select aria-label={t('alarms.severity')} className="input w-auto" value={severity} onChange={(e) => setSeverity(e.target.value)}>
          <option value="">{t('alarms.severity')}: {t('common.all')}</option>
          {SEVERITIES.map((s) => <option key={s} value={s}>{t(`severity.${s}`)}</option>)}
        </select>
      </div>

      {reset.variables != null && (
        <p className="text-sm"><span className="font-medium">{t('alarms.resetCluster')} {clusterName(reset.variables)}:</span>{' '}
          <CmdOutcome pending={reset.isPending} error={reset.error} result={reset.data} /></p>
      )}
      {q.isError && <p className="text-red-600">{errorText(t, q.error)}</p>}
      {q.isSuccess && !items.length && <p className="card text-slate-500">{t('alarms.empty')}</p>}

      <ul className="space-y-2">
        {items.map((a) => (
          <li key={a.id} className={`card space-y-2 border-l-4 ${a.severity === 'critical' ? 'border-l-red-600' : a.severity === 'high' ? 'border-l-orange-500' : 'border-l-slate-300'}`}>
            <div className="flex flex-wrap items-center gap-2">
              <SeverityBadge severity={a.severity} />
              {a.latched && !a.cleared_at && <span className="pill bg-red-100 text-red-800">{t('alarms.latched')}</span>}
            </div>
            <div className="space-y-0.5">
              <p className="text-lg font-semibold leading-snug">{codeLabel(t, a.code)}</p>
              <p className="text-sm text-slate-500">
                {a.cluster_id != null ? <Link className="text-emerald-800 hover:underline" to={`/clusters/${a.cluster_id}`}>{clusterName(a.cluster_id)}</Link> : a.device_id}
                {' · '}{t('alarms.raised')} {dateTime(a.raised_at)}
                {a.job_id && <> · {t('alarms.job')} <Link className="font-mono hover:underline" to={`/jobs/${encodeURIComponent(a.job_id)}`}>{a.job_id}</Link></>}
              </p>
              {a.message && <p className="text-slate-700">{alarmMessage(t, a.code, a.message)}</p>}
              {a.cleared_at && <p className="text-sm text-slate-500">{t('alarms.cleared', { at: dateTime(a.cleared_at) })}</p>}
              {a.acked_at && <p className="text-sm text-emerald-700">{t('alarms.acked', { at: dateTime(a.acked_at) })}{a.ack_note ? ` — ${a.ack_note}` : ''}</p>}
            </div>
            <div className="flex gap-2 empty:hidden">
              {canWrite && a.cluster_id != null && latchedClusters.has(a.cluster_id) && a.latched && !a.cleared_at && (
                <button className="btn-danger flex-1 sm:flex-none" onClick={() => setResetting(a.cluster_id)}>{t('alarms.resetCluster')}</button>
              )}
              {!a.acked_at && <button className="btn-primary flex-1 sm:flex-none" onClick={() => setAcking(a)}>{t('alarms.ack')}</button>}
            </div>
          </li>
        ))}
      </ul>

      <AckDialog alarm={acking} onClose={() => setAcking(null)} />
      <ConfirmDialog open={resetting != null} danger title={t('control.resetTitle', { name: clusterName(resetting) })} body={t('control.resetBody')}
        onClose={() => setResetting(null)} onConfirm={() => resetting != null && reset.mutate(resetting)} />
    </div>
  )
}

function AckDialog({ alarm, onClose }: { alarm: Alarm | null; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [note, setNote] = useState('')
  const m = useMutation({
    mutationFn: () => api.ackAlarm(alarm!.id, note.trim()),
    onSuccess: (acked) => {
      // Stop the toast/sound right away; the WS alarm update will say the same.
      useLive.setState((s) => { const { [acked.id ?? alarm!.id]: _, ...rest } = s.openAlarms; return { openAlarms: rest } })
      qc.invalidateQueries({ queryKey: ['alarms'] })
      qc.invalidateQueries({ queryKey: ['overview'] })
      setNote('')
      onClose()
    },
  })
  const submit = (e: FormEvent) => { e.preventDefault(); m.mutate() }
  return (
    <Dialog open={!!alarm} onClose={onClose} title={t('alarms.ackTitle')}>
      <form onSubmit={submit} className="space-y-3">
        <p className="font-medium">{alarm && codeLabel(t, alarm.code)}</p>
        <div>
          <label className="label" htmlFor="ack-note">{t('alarms.note')}</label>
          <textarea id="ack-note" className="input min-h-24 py-2" value={note} onChange={(e) => setNote(e.target.value)} />
        </div>
        {m.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, m.error)}</p>}
        <div className="grid grid-cols-2 gap-2 sm:flex sm:justify-end">
          <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <button className="btn-primary" disabled={m.isPending}>{t('alarms.ack')}</button>
        </div>
      </form>
    </Dialog>
  )
}
