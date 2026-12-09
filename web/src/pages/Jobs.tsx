import { useMemo, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, JobState } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { JobStateBadge } from '../components/Badge'
import { ReplayedLegend, TripleChart } from '../components/TripleChart'
import { codeLabel, dateTime, dayHm, duration, errorText } from '../format'
import { toPoint } from '../live/merge'
import { useSubscription } from '../live/ws'

const STATES: JobState[] = ['planned', 'synced', 'running', 'done', 'failed', 'missed', 'interrupted', 'cancelled']
const isoDay = (d: Date) => d.toLocaleDateString('sv-SE') // YYYY-MM-DD in local time

function useClusters(farmId?: number) {
  const ov = useQuery({ queryKey: ['overview', farmId], queryFn: () => api.overview(farmId!), enabled: !!farmId })
  return ov.data?.clusters.map((c) => c.cluster) ?? []
}

export function Jobs() {
  const { t } = useTranslation()
  const nav = useNavigate()
  const { farm } = useFarm()
  useSubscription(farm ? { farm_id: farm.id } : null) // job_update → list refresh
  const clusters = useClusters(farm?.id)
  const recipes = useQuery({ queryKey: ['recipes', farm?.id], queryFn: () => api.recipes(farm!.id), enabled: !!farm })
  const [f, setF] = useState({ cluster: 0, greenhouse: 0, state: '', from: isoDay(new Date(Date.now() - 7 * 864e5)), to: isoDay(new Date()) })
  const cluster = clusters.find((c) => c.id === f.cluster)
  const params = {
    cluster_id: f.cluster || undefined, greenhouse_id: f.greenhouse || undefined, state: f.state || undefined,
    from: f.from ? new Date(`${f.from}T00:00:00`).toISOString() : undefined,
    to: f.to ? new Date(`${f.to}T23:59:59.999`).toISOString() : undefined, limit: 200,
  }
  const q = useQuery({ queryKey: ['jobs', params], queryFn: () => api.jobs(params), enabled: !!farm })
  // The API filters by cluster, not farm: keep only this farm's clusters.
  const items = (q.data?.items ?? []).filter((j) => clusters.some((c) => c.id === j.cluster_id))
  const names = useNames(clusters)
  const recipeName = (id: number) => recipes.data?.items.find((r) => r.id === id)?.name ?? `#${id}`

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-end gap-2">
        <FarmSelect />
        <h1 className="sr-only">{t('jobs.title')}</h1>
      </div>
      <div className="card grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-5">
        <div>
          <label className="label" htmlFor="j-c">{t('jobs.cluster')}</label>
          <select id="j-c" className="input" value={f.cluster} onChange={(e) => setF({ ...f, cluster: Number(e.target.value), greenhouse: 0 })}>
            <option value={0}>{t('common.all')}</option>
            {clusters.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="j-g">{t('jobs.greenhouse')}</label>
          <select id="j-g" className="input" value={f.greenhouse} disabled={!cluster} onChange={(e) => setF({ ...f, greenhouse: Number(e.target.value) })}>
            <option value={0}>{t('common.all')}</option>
            {cluster?.greenhouses.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="j-s">{t('jobs.state')}</label>
          <select id="j-s" className="input" value={f.state} onChange={(e) => setF({ ...f, state: e.target.value })}>
            <option value="">{t('common.all')}</option>
            {STATES.map((s) => <option key={s} value={s}>{t(`jobState.${s}`)}</option>)}
          </select>
        </div>
        <div>
          <label className="label" htmlFor="j-f">{t('jobs.from')}</label>
          <input id="j-f" type="date" className="input" value={f.from} onChange={(e) => setF({ ...f, from: e.target.value })} />
        </div>
        <div>
          <label className="label" htmlFor="j-t">{t('jobs.to')}</label>
          <input id="j-t" type="date" className="input" value={f.to} onChange={(e) => setF({ ...f, to: e.target.value })} />
        </div>
      </div>

      {q.isError && <p className="text-red-600">{errorText(t, q.error)}</p>}
      {q.isSuccess && !items.length && <p className="card text-slate-500">{t('jobs.empty')}</p>}
      {items.length > 0 && (
        <div className="card overflow-x-auto p-0">
          <table className="w-full min-w-[48rem] text-left text-sm">
            <thead className="bg-slate-50 text-xs text-slate-500">
              <tr>
                <th className="px-3 py-2">{t('jobs.startAt')}</th><th className="px-3">{t('jobs.cluster')} / {t('jobs.greenhouse')}</th>
                <th className="px-3">{t('jobs.recipe')}</th><th className="px-3">{t('jobs.source')}</th><th className="px-3">{t('jobs.state')}</th>
                <th className="px-3">{t('jobs.duration')}</th><th className="px-3">{t('jobs.fault')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {items.map((j) => (
                <tr key={j.id} className="cursor-pointer hover:bg-emerald-50/50" onClick={() => nav(`/jobs/${encodeURIComponent(j.id)}`)}>
                  <td className="px-3 py-2 whitespace-nowrap tabular-nums">
                    <Link to={`/jobs/${encodeURIComponent(j.id)}`} className="font-medium text-emerald-800 hover:underline" onClick={(e) => e.stopPropagation()}>
                      {dayHm(j.started_at ?? j.start_at)}
                    </Link>
                    {j.shifted && <span className="ml-1 rounded bg-amber-100 px-1 text-xs text-amber-800" title={dayHm(j.planned_start_at)}>{t('jobs.shifted')}</span>}
                  </td>
                  <td className="px-3">{names(j.cluster_id, j.greenhouse_no)}</td>
                  <td className="px-3">{recipeName(j.recipe_id)}</td>
                  <td className="px-3">{t(`source.${j.source}`)}</td>
                  <td className="px-3"><JobStateBadge state={j.state} />{j.state === 'running' && j.step && <span className="ml-1 text-xs text-slate-500">{t(`state.${j.step}`, j.step)}</span>}</td>
                  <td className="px-3 tabular-nums">{duration(j.started_at, j.ended_at)}</td>
                  <td className="px-3 text-red-700">{j.fault_code ? codeLabel(t, j.fault_code) : ''}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  )
}

function useNames(clusters: Cluster[]) {
  return (clusterId: number, ghNo: number) => {
    const c = clusters.find((x) => x.id === clusterId)
    return `${c?.name ?? `#${clusterId}`} / ${c?.greenhouses.find((g) => g.no === ghNo)?.name ?? `#${ghNo}`}`
  }
}

export function JobDetail() {
  const { t } = useTranslation()
  const id = useParams().id!
  const q = useQuery({ queryKey: ['job', id], queryFn: () => api.job(id) })
  const { farm } = useFarm()
  const clusters = useClusters(farm?.id)
  const names = useNames(clusters)
  const recipes = useQuery({ queryKey: ['recipes', farm?.id], queryFn: () => api.recipes(farm!.id), enabled: !!farm })
  useSubscription(q.data ? { cluster_id: q.data.job.cluster_id } : null)

  const points = useMemo(() => (q.data?.telemetry ?? []).map(toPoint).sort((a, b) => a.t - b.t), [q.data])

  if (q.isPending) return <p className="text-slate-500">{t('common.loading')}</p>
  if (q.isError) return <p className="text-red-600">{errorText(t, q.error)}</p>
  const { job } = q.data
  const start = Date.parse(job.started_at ?? job.start_at) - 30_000
  const end = job.ended_at ? Date.parse(job.ended_at) + 30_000 : Math.max(Date.now(), points.at(-1)?.t ?? 0)

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Link to="/jobs" className="text-sm text-emerald-700 hover:underline">← {t('jobs.back')}</Link>
        <h1 className="text-lg font-semibold">{names(job.cluster_id, job.greenhouse_no)}</h1>
        <JobStateBadge state={job.state} />
      </div>
      <section className="card">
        <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-sm sm:grid-cols-4">
          <dt className="text-slate-500">{t('jobs.id')}</dt><dd className="truncate font-mono text-xs">{job.id}</dd>
          <dt className="text-slate-500">{t('jobs.recipe')}</dt><dd>{recipes.data?.items.find((r) => r.id === job.recipe_id)?.name ?? `#${job.recipe_id}`}</dd>
          <dt className="text-slate-500">{t('jobs.startAt')}</dt><dd>{dateTime(job.started_at ?? job.start_at)}</dd>
          <dt className="text-slate-500">{t('jobs.planned')}</dt><dd className={job.shifted ? 'text-amber-700' : ''}>{dateTime(job.planned_start_at)}</dd>
          <dt className="text-slate-500">{t('jobs.duration')}</dt><dd className="tabular-nums">{duration(job.started_at, job.ended_at)}</dd>
          <dt className="text-slate-500">{t('jobs.source')}</dt><dd>{t(`source.${job.source}`)}</dd>
          {job.fault_code && <><dt className="text-slate-500">{t('jobs.fault')}</dt><dd className="font-medium text-red-700">{codeLabel(t, job.fault_code)}</dd></>}
        </dl>
      </section>

      <div className="grid gap-4 lg:grid-cols-[18rem_1fr]">
        <section className="card">
          <h2 className="mb-3 font-semibold">{t('jobs.timeline')}</h2>
          {q.data.steps.length === 0 && <p className="text-sm text-slate-500">{t('jobs.noSteps')}</p>}
          <ol className="relative space-y-3 border-l-2 border-slate-200 pl-4">
            {q.data.steps.map((s, i) => {
              const next = q.data.steps[i + 1]?.ts ?? job.ended_at
              const fault = s.step === 'FAULT'
              return (
                <li key={i} className="relative">
                  <span className={`absolute -left-[1.4rem] top-1 h-3 w-3 rounded-full ${fault ? 'bg-red-600' : 'bg-emerald-600'}`} aria-hidden />
                  <p className={`text-sm font-medium ${fault ? 'text-red-700' : ''}`}>{t(`state.${s.step}`, s.step)}</p>
                  <p className="text-xs text-slate-500 tabular-nums">{dateTime(s.ts)} · {duration(s.ts, next)}</p>
                </li>
              )
            })}
          </ol>
        </section>
        <section className="card space-y-2">
          <h2 className="font-semibold">{t('jobs.chart')}</h2>
          {points.length === 0 ? <p className="text-sm text-slate-500">{t('jobs.noTelemetry')}</p>
            : <>
                <TripleChart points={points} min={start} max={end} className="h-96 w-full" />
                {points.some((p) => p.replayed) && <ReplayedLegend />}
              </>}
        </section>
      </div>
    </div>
  )
}
