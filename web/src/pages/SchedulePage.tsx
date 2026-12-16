import { useMemo, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router'
import { api } from '../api/client'
import type { Cluster, Recipe, Schedule } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'
import { JobStateBadge } from '../components/Badge'
import { dayHm, errorText, hm } from '../format'
import { warningText } from '../scheduleWarnings'
import { useSubscription } from '../live/ws'
import { circPlan, toHM } from '../circulation'

const DAYS = [1, 2, 3, 4, 5, 6, 7]
const hhmm = (s: string) => s.slice(0, 5) // server may send HH:MM:SS

export function SchedulePage() {
  const { t } = useTranslation()
  const { canWrite } = useMe()
  const { farm } = useFarm()
  const fid = farm?.id
  useSubscription(fid ? { farm_id: fid } : null) // job_update → preview refresh
  const ov = useQuery({ queryKey: ['overview', fid], queryFn: () => api.overview(fid!), enabled: !!fid })
  const schedules = useQuery({ queryKey: ['schedules', fid], queryFn: () => api.schedules(fid!), enabled: !!fid })
  const recipes = useQuery({ queryKey: ['recipes', fid], queryFn: () => api.recipes(fid!), enabled: !!fid })
  const [editing, setEditing] = useState<Schedule | 'new' | null>(null)
  const [onlyCluster, setOnlyCluster] = useState(0)

  const clusters = ov.data?.clusters.map((c) => c.cluster) ?? []
  const recipeById = useMemo(() => new Map(recipes.data?.items.map((r) => [r.id, r])), [recipes.data])
  const ghName = (s: Schedule) => {
    const c = clusters.find((x) => x.id === s.cluster_id)
    return `${c?.greenhouses.find((g) => g.id === s.greenhouse_id)?.name ?? '?'} · ${c?.name ?? ''}`
  }
  const days = (d: number[]) => (d.length === 7 ? t('schedule.everyDay') : d.map((x) => t(`weekday.${x}`)).join(' '))
  const list = (schedules.data?.items ?? [])
    .filter((s) => !onlyCluster || s.cluster_id === onlyCluster)
    .sort((a, b) => a.start_time.localeCompare(b.start_time) || ghName(a).localeCompare(ghName(b)))

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2">
        <h1 className="text-xl font-bold">{t('schedule.title')}</h1>
        {canWrite && <button className="btn-primary ml-auto" disabled={!clusters.length} onClick={() => setEditing('new')}>+ {t('schedule.add')}</button>}
      </div>
      <FarmSelect />

      <section className="card space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="font-semibold">{t('schedule.week')}</h2>
          {clusters.length > 1 && (
            <select aria-label={t('schedule.cluster')} className="input w-auto" value={onlyCluster} onChange={(e) => setOnlyCluster(Number(e.target.value))}>
              <option value={0}>{t('schedule.cluster')}: {t('common.all')}</option>
              {clusters.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          )}
        </div>
        {schedules.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, schedules.error)}</p>}
        {ov.isSuccess && !clusters.length && <p className="text-slate-500">{t('schedule.noClusters')}</p>}
        {schedules.isSuccess && !list.length && clusters.length > 0 && <p className="text-slate-500">{t('schedule.empty')}</p>}
        <ul className="-mx-4 divide-y divide-slate-100 border-t border-slate-100 empty:hidden">
          {list.map((s) => (
            <li key={s.id}>
              <button disabled={!canWrite} onClick={() => setEditing(s)}
                className={`flex w-full items-start gap-3 px-4 py-3 text-left enabled:hover:bg-slate-50 enabled:active:bg-slate-100 ${s.enabled ? '' : 'opacity-50'}`}>
                <span className="w-14 shrink-0 text-lg font-semibold tabular-nums">{hhmm(s.start_time)}</span>
                <span className="min-w-0 flex-1">
                  <span className="block font-medium">{ghName(s)}</span>
                  <span className="block text-sm text-slate-500">{recipeById.get(s.recipe_id)?.name ?? `#${s.recipe_id}`} · {days(s.days_of_week)}</span>
                </span>
                {!s.enabled && <span className="pill bg-slate-100 text-slate-600">{t('schedule.disabled')}</span>}
              </button>
            </li>
          ))}
        </ul>
      </section>

      {ov.isSuccess && clusters.length > 0 && <CirculationSection clusters={clusters} recipeById={recipeById} />}

      {fid && <PreviewSection farmId={fid} clusters={clusters} recipeById={recipeById} />}

      <ScheduleDialog schedule={editing} clusters={clusters} recipes={recipes.data?.items ?? []} onClose={() => setEditing(null)} />
    </div>
  )
}

/** Device-side repeat runs (cluster config), so the farm sees how often each greenhouse is watered and when. */
function CirculationSection({ clusters, recipeById }: { clusters: Cluster[]; recipeById: Map<number, Recipe> }) {
  const { t } = useTranslation()
  const on = clusters.filter((c) => c.config?.circulation?.enabled)
  return (
    <section className="card space-y-3">
      <h2 className="font-semibold">{t('schedule.circ.title')}</h2>
      {!on.length && <p className="text-sm text-slate-500">{t('schedule.circ.none')}</p>}
      {on.map((c) => {
        const ci = c.config!.circulation!
        const recipe = ci.recipe_id ? recipeById.get(ci.recipe_id) : undefined
        return (
          <div key={c.id} className="space-y-1">
            <div className="flex items-center gap-2">
              <span className="font-medium">{c.name} · {recipe?.name ?? `#${ci.recipe_id}`}</span>
              <Link className="ml-auto text-sm font-medium text-emerald-700" to={`/clusters/${c.id}#config`}>{t('common.edit')}</Link>
            </div>
            <ul className="divide-y divide-slate-100 text-sm">
              {circPlan(ci, c.greenhouses, recipe).map((r) => (
                <li key={r.no} className="flex flex-wrap gap-x-3 py-1.5">
                  <span className="w-28 shrink-0">{c.greenhouses.find((g) => g.no === r.no)?.name}</span>
                  {r.off ? <span className="text-slate-500">{t('config.circ.mode.off')}</span> : (
                    <span className="tabular-nums">
                      {r.from === r.to ? t('config.circ.allDay') : `${toHM(r.from)}–${toHM(r.to)}`} · {t('schedule.circ.rest', { m: +(r.restS / 60).toFixed(1) })}
                      {r.perDay > 0 && <> · <strong>{t('schedule.circ.perDay', { n: r.perDay })}</strong></>}
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )
      })}
    </section>
  )
}

function PreviewSection({ farmId, clusters, recipeById }: { farmId: number; clusters: Cluster[]; recipeById: Map<number, Recipe> }) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['preview', farmId], queryFn: () => api.preview(farmId), refetchInterval: 60_000 })
  const items = useMemo(() => [...(q.data?.items ?? [])].sort((a, b) => a.start_at.localeCompare(b.start_at)), [q.data])
  const byId = new Map(items.map((j) => [j.id, j]))
  const who = (clusterId: number, ghNo: number) => {
    const c = clusters.find((x) => x.id === clusterId)
    return `${c?.name ?? `#${clusterId}`} / ${c?.greenhouses.find((g) => g.no === ghNo)?.name ?? `#${ghNo}`}`
  }

  return (
    <section className="card space-y-3">
      <h2 className="font-semibold">{t('schedule.preview')}</h2>
      {q.isError && <p className="text-sm text-red-600">{errorText(t, q.error)}</p>}
      {!!q.data?.warnings.length && (
        <div role="alert" className="rounded-lg border border-amber-300 bg-amber-50 p-3">
          <h3 className="mb-1 text-sm font-semibold text-amber-900">⚠ {t('schedule.warnings')}</h3>
          <ul className="list-disc space-y-0.5 pl-5 text-sm text-amber-900">
            {q.data.warnings.map((w, i) => {
              const j = byId.get(w.job_id)
              const txt = warningText(w, j, j ? who(j.cluster_id, j.greenhouse_no) : '', dayHm)
              return <li key={i}>{'raw' in txt ? txt.raw : t(txt.key, txt.params)}</li>
            })}
          </ul>
        </div>
      )}
      {q.isSuccess && !items.length && <p className="text-sm text-slate-500">{t('schedule.previewEmpty')}</p>}
      <ul className="divide-y divide-slate-100">
        {items.map((j) => (
          <li key={j.id} className={`flex items-start gap-3 py-3 ${j.conflict ? '-mx-4 bg-amber-50 px-4' : ''}`}>
            <span className="w-20 shrink-0 font-semibold tabular-nums">
              {dayHm(j.start_at)}
              {j.shifted && <span className="block text-xs font-normal text-amber-700">{t('schedule.shiftedShort', { from: hm(j.planned_start_at) })}</span>}
            </span>
            <span className="min-w-0 flex-1">
              <span className="block font-medium">{who(j.cluster_id, j.greenhouse_no)}</span>
              <span className="block text-sm text-slate-500">{recipeById.get(j.recipe_id)?.name ?? `#${j.recipe_id}`}</span>
            </span>
            <JobStateBadge state={j.state} />
          </li>
        ))}
      </ul>
    </section>
  )
}

type Draft = Omit<Schedule, 'id'>

function ScheduleDialog({ schedule, clusters, recipes, onClose }: { schedule: Schedule | 'new' | null; clusters: Cluster[]; recipes: Recipe[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const open = schedule !== null
  const [d, setD] = useState<Draft | null>(null)
  const [loadedFor, setLoadedFor] = useState<Schedule | 'new' | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  if (open && loadedFor !== schedule) { // reset the form when a different schedule is opened
    setLoadedFor(schedule)
    if (schedule === 'new') {
      const c = clusters[0]
      setD({ cluster_id: c?.id ?? 0, greenhouse_id: c?.greenhouses[0]?.id ?? 0, recipe_id: recipes[0]?.id ?? 0, start_time: '06:00', end_time: null, runs: 1,
        days_of_week: [...DAYS], valid_from: null, valid_to: null, enabled: true })
    } else {
      const { id: _id, ...rest } = schedule
      setD({ ...rest, start_time: hhmm(rest.start_time) })
    }
  }
  const done = () => {
    qc.invalidateQueries({ queryKey: ['schedules'] })
    qc.invalidateQueries({ queryKey: ['preview'] })
    onClose()
  }
  const save = useMutation({
    mutationFn: () => schedule && schedule !== 'new' ? api.updateSchedule(schedule.id, d!) : api.createSchedule(d!),
    onSuccess: done,
  })
  const del = useMutation({ mutationFn: () => api.deleteSchedule((schedule as Schedule).id), onSuccess: done })
  const cluster = clusters.find((c) => c.id === d?.cluster_id)
  const toggleDay = (day: number) => d && setD({ ...d, days_of_week: d.days_of_week.includes(day) ? d.days_of_week.filter((x) => x !== day) : [...d.days_of_week, day].sort() })
  const submit = (e: FormEvent) => { e.preventDefault(); save.mutate() }
  const badRange = !!(d?.valid_from && d.valid_to && d.valid_from > d.valid_to)

  return (
    <Dialog open={open} onClose={onClose} title={t(schedule === 'new' ? 'schedule.add' : 'schedule.edit')}>
      {d && (
        <form onSubmit={submit} className="space-y-3">
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className="label" htmlFor="s-c">{t('schedule.cluster')}</label>
              <select id="s-c" className="input" value={d.cluster_id} onChange={(e) => {
                const c = clusters.find((x) => x.id === Number(e.target.value))
                setD({ ...d, cluster_id: Number(e.target.value), greenhouse_id: c?.greenhouses[0]?.id ?? 0 })
              }}>
                {clusters.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </div>
            <div>
              <label className="label" htmlFor="s-g">{t('schedule.greenhouse')}</label>
              <select id="s-g" className="input" value={d.greenhouse_id ?? ''} onChange={(e) => setD({ ...d, greenhouse_id: Number(e.target.value) })}>
                {cluster?.greenhouses.map((g) => <option key={g.id} value={g.id}>{g.no}. {g.name}</option>)}
              </select>
            </div>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className="label" htmlFor="s-r">{t('schedule.recipe')}</label>
              <select id="s-r" className="input" value={d.recipe_id} onChange={(e) => setD({ ...d, recipe_id: Number(e.target.value) })}>
                {recipes.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
              </select>
            </div>
            <div>
              <label className="label" htmlFor="s-t">{t('schedule.time')}</label>
              <input id="s-t" className="input" type="time" required value={d.start_time} onChange={(e) => setD({ ...d, start_time: e.target.value })} />
            </div>
          </div>
          <p className="text-xs text-slate-500">
            {t('schedule.onceHint')} {cluster && <Link className="font-medium text-emerald-700" to={`/clusters/${cluster.id}#config`}>{t('schedule.circ.open')}</Link>}
          </p>
          <fieldset>
            <legend className="label">{t('schedule.days')}</legend>
            <div className="flex flex-wrap gap-1">
              {DAYS.map((day) => (
                <label key={day} className={`flex min-h-11 min-w-11 cursor-pointer items-center justify-center rounded-xl border px-2 sm:min-h-9 ${d.days_of_week.includes(day) ? 'border-emerald-600 bg-emerald-50 font-semibold text-emerald-800' : 'border-slate-300'}`}>
                  <input type="checkbox" className="sr-only" checked={d.days_of_week.includes(day)} onChange={() => toggleDay(day)} />
                  {t(`weekday.${day}`)}
                </label>
              ))}
            </div>
          </fieldset>
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className="label" htmlFor="s-vf">{t('schedule.validFrom')}</label>
              <input id="s-vf" className="input" type="date" value={d.valid_from ?? ''} onChange={(e) => setD({ ...d, valid_from: e.target.value || null })} />
            </div>
            <div>
              <label className="label" htmlFor="s-vt">{t('schedule.validTo')}</label>
              <input id="s-vt" className="input" type="date" value={d.valid_to ?? ''} onChange={(e) => setD({ ...d, valid_to: e.target.value || null })} />
            </div>
          </div>
          <label className="flex min-h-11 items-center gap-3">
            <input type="checkbox" className="h-5 w-5 accent-emerald-700" checked={d.enabled} onChange={(e) => setD({ ...d, enabled: e.target.checked })} />
            {t('schedule.enabled')}
          </label>
          {(save.isError || del.isError) && <p role="alert" className="text-sm text-red-600">{errorText(t, (save.error ?? del.error)!)}</p>}
          <div className="flex flex-wrap justify-end gap-2 pt-2">
            {schedule !== 'new' && <button type="button" className="btn-ghost mr-auto text-red-700" onClick={() => setConfirmDelete(true)}>{t('common.delete')}</button>}
            <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
            <button className="btn-primary" disabled={save.isPending || !d.days_of_week.length || !d.recipe_id || !d.greenhouse_id || badRange}>{t('common.save')}</button>
          </div>
          <ConfirmDialog open={confirmDelete} danger title={t('schedule.deleteConfirm')} onClose={() => setConfirmDelete(false)} onConfirm={() => del.mutate()} />
        </form>
      )}
    </Dialog>
  )
}
