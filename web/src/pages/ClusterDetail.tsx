import { useMemo } from 'react'
import { Link, useParams } from 'react-router'
import { useMutation, useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, Telemetry } from '../api/types'
import { useLive } from '../live/store'
import { useSubscription } from '../live/ws'
import { activeZone, useClusterSeries, useSeedLive } from '../live/hooks'
import { WINDOW_MS, type Point } from '../live/merge'
import { EChart } from '../components/EChart'
import { ms, num } from '../format'

export function ClusterDetail() {
  const { t } = useTranslation()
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
        <PingButton clusterId={id} />
      </div>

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
        <Chart15 points={points} labels={[t('cluster.pressure') + ' (bar)', t('cluster.ec') + ' (mS/cm)', t('cluster.ph')]} />
      </section>

      <IOPanel tel={tel} cluster={cluster} />
    </div>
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

function PingButton({ clusterId }: { clusterId: number }) {
  const { t } = useTranslation()
  const m = useMutation({ mutationFn: () => api.ping(clusterId) })
  let msg = ''
  if (m.isPending) msg = t('cluster.pinging')
  else if (m.isError) msg = t('common.error', { msg: m.error.message })
  else if (m.data) msg = !m.data.ack ? t('cluster.noAck') : m.data.ack.ok ? t('cluster.rtt', { ms: m.data.ack.rtt_ms }) : t('cluster.rejected', { reason: m.data.ack.reason })
  return (
    <span className="ml-auto flex items-center gap-2">
      <span className="text-sm text-slate-600" role="status">{msg}</span>
      <button className="btn-ghost py-1" disabled={m.isPending} onClick={() => m.mutate()}>{t('cluster.ping')}</button>
    </span>
  )
}

const COLORS = ['#2563eb', '#059669', '#d97706']
const FIELDS = ['pressure_bar', 'ec', 'ph'] as const

/** Three stacked panels sharing one time axis: pressure, EC, pH. */
function Chart15({ points, labels }: { points: Point[]; labels: string[] }) {
  const option = useMemo(() => {
    const now = Date.now()
    const grids = FIELDS.map((_, i) => ({ left: 48, right: 12, top: `${7 + i * 32}%`, height: '22%' }))
    return {
      animation: false,
      tooltip: { trigger: 'axis' },
      axisPointer: { link: [{ xAxisIndex: 'all' }] },
      grid: grids,
      xAxis: FIELDS.map((_, i) => ({
        type: 'time', gridIndex: i, min: now - WINDOW_MS, max: now, axisLabel: { show: i === FIELDS.length - 1 },
      })),
      yAxis: FIELDS.map((_, i) => ({
        type: 'value', gridIndex: i, scale: true, name: labels[i], nameTextStyle: { align: 'left' }, splitNumber: 3,
      })),
      series: FIELDS.map((f, i) => ({
        type: 'line', name: labels[i], xAxisIndex: i, yAxisIndex: i, showSymbol: false, connectNulls: false,
        lineStyle: { width: 1.5, color: COLORS[i] }, itemStyle: { color: COLORS[i] },
        data: points.map((p) => [p.t, p[f]]),
      })),
    }
  }, [points, labels])
  return <EChart option={option} className="h-80 w-full" />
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
    <section className="card">
      <h2 className="mb-3 font-semibold">{t('cluster.io')}</h2>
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
    </section>
  )
}
