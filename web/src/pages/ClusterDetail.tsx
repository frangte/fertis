import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, Telemetry } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { activeZone, useClusterSeries, useSeedLive } from '../live/hooks'
import { WINDOW_MS } from '../live/merge'
import { ReplayedLegend, TripleChart } from '../components/TripleChart'
import { RigDiagram } from '../components/RigDiagram'
import { ClusterControls } from '../components/ClusterControls'
import { ConfigEditor } from '../components/ConfigEditor'
import { useMe } from '../components/useMe'
import { CommandLog } from '../components/CommandLog'
import { ms, num } from '../format'

export function ClusterDetail() {
  const { t } = useTranslation()
  const { canWrite } = useMe()
  const id = Number(useParams().id)
  const q = useQuery({ queryKey: ['cluster', id], queryFn: () => api.cluster(id) })
  useSubscription({ cluster_id: id })
  useSeedLive(id, q.data?.live)
  const live = useLive((s) => s.live[id]) ?? q.data?.live
  const lat = useLive((s) => s.latency[id])
  const points = useClusterSeries(id)

  if (q.isPending) return <p className="text-slate-500">{t('common.loading')}</p>
  if (q.isError) return <p className="text-red-600">{t('common.error', { msg: q.error.message })}</p>
  const { cluster } = q.data
  const tel = live?.telemetry ?? null
  const zone = activeZone(tel?.b8_relays)

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Link to="/" className="text-sm text-emerald-700 hover:underline">← {t('cluster.back')}</Link>
        <h1 className="text-xl font-semibold">{cluster.name}</h1>
        <span className="text-sm text-slate-500">{t('cluster.device')}: {cluster.device_id}</span>
        <span className={`rounded-full px-2 py-0.5 text-xs font-medium ${live?.online ? 'bg-emerald-100 text-emerald-800' : 'bg-slate-200 text-slate-600'}`}>
          {live?.online ? t('cluster.online') : t('cluster.offline')}
        </span>
        <ClusterLabel cluster={cluster} canWrite={canWrite} />
      </div>

      <section className="card space-y-3">
        {canWrite && <ClusterControls cluster={cluster} live={live} />}
        <RigDiagram tel={tel} cluster={cluster} />
      </section>

      {live?.fault && (
        <p role="alert" className="rounded-lg bg-red-50 px-3 py-2 font-medium text-red-700">
          {t('cluster.fault')}: {live.fault.code}{live.fault.message ? ` — ${live.fault.message}` : ''}
        </p>
      )}

      <section className="card">
        <h2 className="mb-3 font-semibold">{t('cluster.readings')}</h2>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
          <Reading label={t('cluster.pressure')} value={num(tel?.pressure_bar)} unit="bar" />
          <Reading label={t('cluster.pressure2')} value={num(tel?.pressure2_bar)} unit="bar" />
          <Reading label={t('cluster.ec')} value={num(tel?.ec)} unit="mS/cm" />
          <Reading label={t('cluster.ph')} value={num(tel?.ph)} unit="" />
          <Reading label={t('cluster.temp')} value={num(tel?.water_temp_c, 1)} unit="°C" />
        </div>
        <dl className="mt-4 grid grid-cols-2 gap-x-4 gap-y-1 text-sm sm:grid-cols-4">
          <dt className="text-slate-500">{t('cluster.mode')}</dt><dd>{live?.mode ? t(`mode.${live.mode}`) : '—'}</dd>
          <dt className="text-slate-500">{t('cluster.state')}</dt>
          <dd className={live?.state === 'FAULT' ? 'font-semibold text-red-700' : ''}>{live?.state ? t(`state.${live.state}`, live.state) : '—'}</dd>
          <dt className="text-slate-500">{t('cluster.active')}</dt>
          <dd>{zone ? cluster.greenhouses.find((g) => g.no === zone)?.name ?? `#${zone}` : '—'}</dd>
          <dt className="text-slate-500">{t('cluster.job')}</dt><dd className="truncate font-mono text-xs">{live?.job_id || '—'}</dd>
          <dt className="text-slate-500">{t('cluster.latency')}</dt><dd>{ms(lat?.e2e ?? live?.latency_ms)}</dd>
          <dt className="text-slate-500">{t('cluster.buffer')}</dt><dd>{live?.buffer_len ?? '—'}</dd>
        </dl>
      </section>

      <section className="card">
        <h2 className="mb-2 font-semibold">{t('cluster.chart15')}</h2>
        {points.length === 0 ? <p className="text-sm text-slate-500">{t('cluster.noData')}</p> : null}
        <TripleChart points={points} min={Date.now() - WINDOW_MS} max={Date.now()} />
        {points.some((p) => p.replayed) && <ReplayedLegend />}
      </section>

      <Collapsible title={t('cluster.io')}><IOPanel tel={tel} cluster={cluster} /></Collapsible>
      {canWrite && <Collapsible title={t('config.title')}><ConfigEditor cluster={cluster} /></Collapsible>}
      <section className="card">
        <h2 className="mb-3 font-semibold">{t('commands.title')}</h2>
        <CommandLog clusterId={id} />
      </section>
    </div>
  )
}

function Collapsible({ title, children }: { title: string; children: ReactNode }) {
  const [open, setOpen] = useState(false)
  return (
    <details className="card" open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}>
      <summary className="cursor-pointer font-semibold">{title}</summary>
      {open && <div className="mt-3">{children}</div>}
    </details>
  )
}

function Reading({ label, value, unit }: { label: string; value: string; unit: string }) {
  return (
    <div className="rounded-lg bg-slate-50 p-3">
      <div className="text-xs text-slate-500">{label}</div>
      <div className="font-mono text-2xl tabular-nums">{value}<span className="ml-1 text-sm text-slate-500">{unit}</span></div>
    </div>
  )
}

function Bit({ on, label, danger }: { on: boolean; label: string; danger?: boolean }) {
  const color = on ? (danger ? 'bg-red-500' : 'bg-emerald-500') : 'bg-slate-300'
  return (
    <li className="flex items-center gap-2 text-sm">
      <span className={`h-3 w-3 shrink-0 rounded-full ${color}`} aria-hidden />
      <span className={on ? 'font-medium' : 'text-slate-500'}>{label}</span>
      <span className="sr-only">{on ? 'ON' : 'OFF'}</span>
    </li>
  )
}

function IOPanel({ tel, cluster }: { tel: Telemetry | null; cluster: Cluster }) {
  const { t } = useTranslation()
  const bits = (s?: string) => Array.from({ length: 8 }, (_, i) => s?.[i] === '1')
  const b8 = bits(tel?.b8_relays), e8 = bits(tel?.e8_relays), di = bits(tel?.di)
  const ghName = (n: number) => cluster.greenhouses.find((g) => g.no === n)?.name
  const b8Label = (i: number) => i < 5 ? `R${i + 1} · ${t('io.zone', { n: i + 1 })}${ghName(i + 1) ? ` (${ghName(i + 1)})` : ''}`
    : `R${i + 1} · ${t(i === 5 ? 'io.pump' : i === 6 ? 'io.alarm' : 'io.spare')}`
  const pairName = (n: number) => cluster.config?.dosing_pairs?.find((p) => p.no === n)?.name
  const e8Label = (i: number) => i < 5 ? `R${i + 1} · ${t('io.pair', { n: i + 1 })}${pairName(i + 1) ? ` (${pairName(i + 1)})` : ''}` : `R${i + 1} · ${t('io.spare')}`

  return (
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <div><h3 className="mb-2 text-sm font-semibold text-slate-600">{t('io.b8')}</h3>
          <ul className="space-y-1">{b8.map((on, i) => <Bit key={i} on={on} label={b8Label(i)} danger={i === 6} />)}</ul></div>
        <div><h3 className="mb-2 text-sm font-semibold text-slate-600">{t('io.e8')}</h3>
          <ul className="space-y-1">{e8.map((on, i) => <Bit key={i} on={on} label={e8Label(i)} />)}</ul></div>
        <div><h3 className="mb-2 text-sm font-semibold text-slate-600">{t('io.di')}</h3>
          <ul className="space-y-1">{di.map((on, i) => <Bit key={i} on={on} label={`DI${i + 1} · ${t(`io.di${i + 1}`)}`} danger={[1, 2, 4].includes(i)} />)}</ul></div>
        <div><h3 className="mb-2 text-sm font-semibold text-slate-600">{t('io.rs485')}</h3>
          <ul className="space-y-1">
            <Bit on={!!tel?.rs485.e8} label={`${t('io.e8')}: ${tel ? t(tel.rs485.e8 ? 'io.ok' : 'io.lost') : '—'}`} />
            <Bit on={!!tel?.rs485.probe} label={`${t('io.probe')}: ${tel ? t(tel.rs485.probe ? 'io.ok' : 'io.lost') : '—'}`} />
          </ul>
          <p className="mt-3 font-mono text-xs text-slate-500">AI mA: {tel?.ai_ma.map((v) => v.toFixed(2)).join(' / ') ?? '—'}</p>
        </div>
    </div>
  )
}

/** The cluster's label: a picker for admins, plain text for members. Labels come with the farm overview. */
function ClusterLabel({ cluster, canWrite }: { cluster: Cluster; canWrite: boolean }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const ov = useQuery({ queryKey: ['overview', cluster.farm_id], queryFn: () => api.overview(cluster.farm_id) })
  const labels = ov.data?.labels ?? []
  const m = useMutation({
    mutationFn: (id: number | null) => api.setClusterLabel(cluster.id, id),
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['cluster', cluster.id] })
      qc.invalidateQueries({ queryKey: ['overview', cluster.farm_id] })
    },
  })
  if (!canWrite) {
    const l = labels.find((x) => x.id === cluster.label_id)
    return l ? <span className="rounded-full bg-sky-100 px-2 py-0.5 text-xs font-medium text-sky-800">{l.name}</span> : null
  }
  if (labels.length === 0) return null
  return (
    <label className="ml-auto flex items-center gap-2 text-sm">
      <span className="text-slate-500">{t('label.title')}</span>
      <select className="input w-auto py-1" value={cluster.label_id ?? ''} disabled={m.isPending}
        onChange={(e) => m.mutate(e.target.value ? Number(e.target.value) : null)}>
        <option value="">{t('label.none')}</option>
        {labels.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
      </select>
      {m.isError && <span role="alert" className="text-red-600">{m.error.message}</span>}
    </label>
  )
}
