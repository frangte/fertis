import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, Telemetry } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { useClusterSeries, useSeedLive } from '../live/hooks'
import { WINDOW_MS } from '../live/merge'
import { ReplayedLegend, TripleChart } from '../components/TripleChart'
import { RigDiagram } from '../components/RigDiagram'
import { ClusterControls, PingButton } from '../components/ClusterControls'
import { ConfigEditor } from '../components/ConfigEditor'
import { useMe } from '../components/useMe'
import { CommandLog } from '../components/CommandLog'
import { Icon } from '../components/Icon'
import { StatusLine, StatusPill } from '../components/ClusterStatus'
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

  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <Link to="/" className="-ml-1 inline-flex items-center text-sm font-medium text-emerald-700"><Icon name="back" className="h-5 w-5" />{t('cluster.back')}</Link>
        <div className="flex items-start justify-between gap-3">
          <h1 className="text-2xl font-bold leading-tight">{cluster.name}</h1>
          <StatusPill live={live} />
        </div>
        <StatusLine live={live} cluster={cluster} />
        <ClusterLabel cluster={cluster} canWrite={canWrite} />
      </div>

      {canWrite && <ClusterControls cluster={cluster} live={live} />}

      <section className={`space-y-2 ${live?.online ? '' : 'opacity-60'}`} aria-label={t('cluster.readings')}>
        <div className="grid grid-cols-2 gap-2">
          <Reading big label="EC" value={num(tel?.ec)} unit="mS/cm" />
          <Reading big label="pH" value={num(tel?.ph)} />
        </div>
        <div className="grid grid-cols-3 gap-2">
          <Reading label={t('cluster.pressure')} value={num(tel?.pressure_bar)} unit="bar" />
          <Reading label={t('cluster.pressure2')} value={num(tel?.pressure2_bar)} unit="bar" />
          <Reading label={t('cluster.temp')} value={num(tel?.water_temp_c, 1)} unit="°C" />
        </div>
      </section>

      <section className="card">
        <h2 className="mb-2 font-semibold">{t('cluster.chart15')}</h2>
        {points.length === 0 && <p className="text-sm text-slate-500">{t('cluster.noData')}</p>}
        <TripleChart points={points} min={Date.now() - WINDOW_MS} max={Date.now()} />
        {points.some((p) => p.replayed) && <ReplayedLegend />}
      </section>

      <Collapsible title={t('cluster.rig')}><RigDiagram tel={tel} cluster={cluster} /></Collapsible>
      <Collapsible title={t('cluster.io')}><IOPanel tel={tel} cluster={cluster} /></Collapsible>
      {canWrite && <Collapsible id="config" title={t('config.title')}><ConfigEditor cluster={cluster} /></Collapsible>}
      <Collapsible title={t('cluster.tech')}>
        <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-sm sm:grid-cols-4">
          <dt className="text-slate-500">{t('cluster.device')}</dt><dd className="font-mono">{cluster.device_id}</dd>
          <dt className="text-slate-500">{t('cluster.mode')}</dt><dd>{live?.mode ? t(`mode.${live.mode}`) : '—'}</dd>
          <dt className="text-slate-500">{t('cluster.state')}</dt><dd>{live?.state ? t(`state.${live.state}`, live.state) : '—'}</dd>
          <dt className="text-slate-500">{t('cluster.job')}</dt><dd className="truncate font-mono text-xs">{live?.job_id || '—'}</dd>
          <dt className="text-slate-500">{t('cluster.latency')}</dt><dd>{ms(lat?.e2e ?? live?.latency_ms)}</dd>
          <dt className="text-slate-500">{t('cluster.buffer')}</dt><dd>{live?.buffer_len ?? '—'}</dd>
        </dl>
        {canWrite && <div className="mt-3"><PingButton clusterId={cluster.id} /></div>}
        <h3 className="mb-2 mt-4 text-sm font-semibold text-slate-600">{t('commands.title')}</h3>
        <CommandLog clusterId={id} />
      </Collapsible>
    </div>
  )
}

/** Starts open and scrolled into view when the URL hash is its id (links like /clusters/3#config). */
function Collapsible({ title, id, children }: { title: string; id?: string; children: ReactNode }) {
  const { hash } = useLocation()
  const linked = !!id && hash === `#${id}`
  const [open, setOpen] = useState(linked)
  const ref = useRef<HTMLDetailsElement>(null)
  useEffect(() => { if (linked) ref.current?.scrollIntoView({ block: 'start' }) }, [linked])
  return (
    <details ref={ref} id={id} className="card group" open={open} onToggle={(e) => setOpen((e.target as HTMLDetailsElement).open)}>
      <summary className="-m-4 flex min-h-11 cursor-pointer list-none items-center justify-between p-4 font-semibold">
        {title}<Icon name="back" className="h-5 w-5 -rotate-90 text-slate-400 transition group-open:rotate-90" />
      </summary>
      {open && <div className="mt-6">{children}</div>}
    </details>
  )
}

function Reading({ label, value, unit, big }: { label: string; value: string; unit?: string; big?: boolean }) {
  return (
    <div className="card p-3">
      <div className="text-xs font-medium text-slate-500">{label}</div>
      <div className={`font-semibold tabular-nums ${big ? 'text-4xl' : 'text-xl'}`}>{value}{unit && <span className="ml-1 text-sm font-normal text-slate-500">{unit}</span>}</div>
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
    <label className="flex items-center gap-2 pt-1 text-sm">
      <span className="text-slate-500">{t('label.title')}</span>
      <select className="input w-auto" value={cluster.label_id ?? ''} disabled={m.isPending}
        onChange={(e) => m.mutate(e.target.value ? Number(e.target.value) : null)}>
        <option value="">{t('label.none')}</option>
        {labels.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
      </select>
      {m.isError && <span role="alert" className="text-red-600">{m.error.message}</span>}
    </label>
  )
}
