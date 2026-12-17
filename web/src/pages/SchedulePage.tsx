import { useMemo, useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, PreviewJob, Recipe, Schedule } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useMe } from '../components/useMe'
import { dayHm, errorText } from '../format'
import { warningText } from '../scheduleWarnings'
import { useSubscription } from '../live/ws'
import { ScheduleCalendar } from '../components/ScheduleCalendar'
import { NumberInput } from '../components/NumberInput'
import { dateRange, defaultValidity, groupJobs, isoWeekday, previewRange, spacing, weekRange, ymd } from '../scheduleWizard'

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

  const today = ymd(new Date())
  const clusters = ov.data?.clusters.map((c) => c.cluster) ?? []
  const recipeById = useMemo(() => new Map(recipes.data?.items.map((r) => [r.id, r])), [recipes.data])
  const ghName = (s: Schedule) => {
    const c = clusters.find((x) => x.id === s.cluster_id)
    const gh = s.greenhouse_id == null ? t('schedule.allGreenhouses') : c?.greenhouses.find((g) => g.id === s.greenhouse_id)?.name ?? '?'
    return `${gh} · ${c?.name ?? ''}`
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

      {fid && (
        <WeekSection farmId={fid} clusters={clusters.filter((c) => !onlyCluster || c.id === onlyCluster)}
          onPick={canWrite ? (j) => { const s = schedules.data?.items.find((x) => x.id === j.schedule_id); if (s) setEditing(s) } : undefined}
          filter={clusters.length > 1 && (
            <select aria-label={t('schedule.cluster')} className="input w-auto" value={onlyCluster} onChange={(e) => setOnlyCluster(Number(e.target.value))}>
              <option value={0}>{t('schedule.cluster')}: {t('common.all')}</option>
              {clusters.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </select>
          )} />
      )}

      <section className="card space-y-3">
        <h2 className="font-semibold">{t('schedule.list')}</h2>
        {schedules.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, schedules.error)}</p>}
        {ov.isSuccess && !clusters.length && <p className="text-slate-500">{t('schedule.noClusters')}</p>}
        {schedules.isSuccess && !list.length && clusters.length > 0 && <p className="text-slate-500">{t('schedule.empty')}</p>}
        <ul className="-mx-4 divide-y divide-slate-100 border-t border-slate-100 empty:hidden">
          {list.map((s) => (
            <li key={s.id}>
              <button disabled={!canWrite} onClick={() => setEditing(s)}
                className={`flex w-full items-start gap-3 px-4 py-3 text-left enabled:hover:bg-slate-50 enabled:active:bg-slate-100 ${s.enabled ? '' : 'opacity-50'}`}>
                <span className="min-w-0 flex-1">
                  <span className="block text-lg font-semibold tabular-nums">
                    {hhmm(s.start_time)}{s.runs > 1 && s.end_time && <>–{hhmm(s.end_time)} <span className="text-sm font-medium text-slate-600">· {t('schedule.runsPerDay', { n: s.runs })}</span></>}
                  </span>
                  <span className="block font-medium">{ghName(s)}</span>
                  <span className="block text-sm text-slate-500">
                    {recipeById.get(s.recipe_id)?.name ?? `#${s.recipe_id}`} · {days(s.days_of_week)}
                    {s.valid_to && <> · {t('schedule.until', { d: `${s.valid_to.slice(8, 10)}/${s.valid_to.slice(5, 7)}` })}</>}
                  </span>
                </span>
                {s.valid_to && s.valid_to < today && <span className="pill bg-amber-100 text-amber-900">{t('schedule.expired')}</span>}
                {!s.enabled && <span className="pill bg-slate-100 text-slate-600">{t('schedule.disabled')}</span>}
              </button>
            </li>
          ))}
        </ul>
      </section>


      <ScheduleDialog schedule={editing} clusters={clusters} recipes={recipes.data?.items ?? []} onClose={() => setEditing(null)} />
    </div>
  )
}

/** This week as a calendar: today → +6 days, one tab per greenhouse; past runs show how they went. */
function WeekSection({ farmId, clusters, onPick, filter }: { farmId: number; clusters: Cluster[]; onPick?: (j: PreviewJob) => void; filter: React.ReactNode }) {
  const { t } = useTranslation()
  const range = weekRange() // same strings all day, so the query key is stable
  const q = useQuery({ queryKey: ['preview', farmId, range.from], queryFn: () => api.preview(farmId, range), refetchInterval: 60_000 })
  const items = q.data?.items ?? []
  const byId = new Map(items.map((j) => [j.id, j]))
  const who = (clusterId: number, ghNo: number) => {
    const c = clusters.find((x) => x.id === clusterId)
    return `${c?.name ?? `#${clusterId}`} / ${c?.greenhouses.find((g) => g.no === ghNo)?.name ?? `#${ghNo}`}`
  }
  const tabs = clusters.flatMap((c) => c.greenhouses.filter((g) => g.enabled).map((g) => ({ id: g.id, name: g.name, cluster: c.name })))
  const dup = new Set(tabs.map((g) => g.name)).size < tabs.length // same name in two clusters: say which
  const ghs = tabs.map((g) => ({ id: g.id, name: dup ? `${g.cluster} · ${g.name}` : g.name }))
  const jobs = useMemo(() => groupJobs(q.data?.items ?? []), [q.data])
  const dates = dateRange(range.from, range.to)

  return (
    <section className="card space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="font-semibold">{t('schedule.week')}</h2>
        {filter}
      </div>
      {q.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, q.error)}</p>}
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
      {q.isSuccess && <ScheduleCalendar greenhouses={ghs} dates={dates} jobs={jobs} onPick={onPick} />}
    </section>
  )
}

type Draft = Omit<Schedule, 'id'>
const STEPS = ['schedule.step.schedule', 'schedule.step.times', 'schedule.step.preview'] as const

function ScheduleDialog({ schedule, clusters, recipes, onClose }: { schedule: Schedule | 'new' | null; clusters: Cluster[]; recipes: Recipe[]; onClose: () => void }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const open = schedule !== null
  const [d, setD] = useState<Draft | null>(null)
  const [step, setStep] = useState(0)
  const [loadedFor, setLoadedFor] = useState<Schedule | 'new' | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  if (open && loadedFor !== schedule) { // reset the form when a different schedule is opened
    setLoadedFor(schedule)
    setStep(0)
    if (schedule === 'new') {
      const c = clusters[0]
      setD({ cluster_id: c?.id ?? 0, greenhouse_id: null, recipe_id: recipes[0]?.id ?? 0, start_time: '06:00', end_time: null, runs: 1,
        days_of_week: [...DAYS], ...defaultValidity(), enabled: true })
    } else {
      const { id: _id, ...rest } = schedule
      setD({ ...rest, start_time: hhmm(rest.start_time), end_time: rest.end_time && hhmm(rest.end_time) })
    }
  }
  const done = () => {
    qc.invalidateQueries({ queryKey: ['schedules'] })
    qc.invalidateQueries({ queryKey: ['preview'] })
    onClose()
  }
  // end_time only exists when runs > 1; the server rejects a stray one.
  const body: Draft | null = d && { ...d, end_time: d.runs > 1 ? d.end_time : null }
  const editId = schedule && schedule !== 'new' ? schedule.id : undefined
  const save = useMutation({
    mutationFn: () => editId ? api.updateSchedule(editId, body!) : api.createSchedule(body!),
    onSuccess: done,
  })
  const del = useMutation({ mutationFn: () => api.deleteSchedule(editId!), onSuccess: done })
  const cluster = clusters.find((c) => c.id === d?.cluster_id)
  const toggleDay = (day: number) => d && setD({ ...d, days_of_week: d.days_of_week.includes(day) ? d.days_of_week.filter((x) => x !== day) : [...d.days_of_week, day].sort() })

  const badRange = !!(d?.valid_from && d.valid_to && d.valid_from > d.valid_to)
  const multi = !!d && d.runs > 1
  const gap = d && spacing(d.start_time, d.end_time, d.runs)
  const okStep1 = !!d && !!d.cluster_id && !!d.recipe_id && d.days_of_week.length > 0 && !badRange
  const okStep2 = !!d && !!d.start_time && Number.isInteger(d.runs) && d.runs >= 1 && d.runs <= 24 && (!multi || (!!d.end_time && d.end_time > d.start_time))
  const ok = [okStep1, okStep2, okStep1 && okStep2][step]

  const range = useMemo(() => previewRange(d?.valid_from ?? null, d?.valid_to ?? null), [d?.valid_from, d?.valid_to, step === 2]) // eslint-disable-line react-hooks/exhaustive-deps
  const pv = useQuery({
    queryKey: ['previewDraft', body, editId, range],
    queryFn: () => api.previewDraft({ schedule: body!, replace_id: editId, ...range }),
    enabled: open && step === 2 && ok,
  })
  const ghs = (cluster?.greenhouses ?? []).filter((g) => (d?.greenhouse_id == null ? g.enabled : g.id === d.greenhouse_id))
  const byNo = useMemo(() => new Map((pv.data?.items ?? []).map((j) => [j.id, j])), [pv.data])
  const dates = useMemo(() => dateRange(range.from, range.to), [range])
  const runsOn = (date: string) => !!d && d.days_of_week.includes(isoWeekday(date)) && (!d.valid_from || date >= d.valid_from) && (!d.valid_to || date <= d.valid_to)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (!ok) return
    if (step < 2) setStep(step + 1); else save.mutate()
  }

  return (
    <Dialog open={open} onClose={onClose} title={t(schedule === 'new' ? 'schedule.add' : 'schedule.edit')}>
      {d && (
        <form onSubmit={submit} className="space-y-3">
          <ol className="flex gap-1 text-xs" aria-label={t('schedule.steps')}>
            {STEPS.map((k, i) => (
              <li key={k} aria-current={i === step ? 'step' : undefined}
                className={`flex-1 rounded-full px-2 py-1 text-center ${i === step ? 'bg-emerald-600 font-semibold text-white' : i < step ? 'bg-emerald-50 text-emerald-800' : 'bg-slate-100 text-slate-500'}`}>
                {i + 1} {t(k)}
              </li>
            ))}
          </ol>

          {step === 0 && (
            <>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="label" htmlFor="s-c">{t('schedule.cluster')}</label>
                  <select id="s-c" className="input" value={d.cluster_id} onChange={(e) => setD({ ...d, cluster_id: Number(e.target.value), greenhouse_id: null })}>
                    {clusters.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                  </select>
                </div>
                <div>
                  <label className="label" htmlFor="s-g">{t('schedule.greenhouse')}</label>
                  <select id="s-g" className="input" value={d.greenhouse_id ?? ''} onChange={(e) => setD({ ...d, greenhouse_id: e.target.value ? Number(e.target.value) : null })}>
                    <option value="">{t('schedule.allGreenhouses')}</option>
                    {cluster?.greenhouses.map((g) => <option key={g.id} value={g.id}>{g.no}. {g.name}</option>)}
                  </select>
                </div>
              </div>
              <div>
                <label className="label" htmlFor="s-r">{t('schedule.recipe')}</label>
                <select id="s-r" className="input" value={d.recipe_id} onChange={(e) => setD({ ...d, recipe_id: Number(e.target.value) })}>
                  {recipes.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
                </select>
              </div>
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
              {badRange && <p role="alert" className="text-sm text-red-600">{t('schedule.badRange')}</p>}
              <label className="flex min-h-11 items-center gap-3">
                <input type="checkbox" className="h-5 w-5 accent-emerald-700" checked={d.enabled} onChange={(e) => setD({ ...d, enabled: e.target.checked })} />
                {t('schedule.enabled')}
              </label>
            </>
          )}

          {step === 1 && (
            <>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="label" htmlFor="s-t">{t('schedule.time')}</label>
                  <input id="s-t" className="input" type="time" required value={d.start_time} onChange={(e) => setD({ ...d, start_time: e.target.value })} />
                </div>
                <div>
                  <label className="label" htmlFor="s-n">{t('schedule.runs')}</label>
                  <NumberInput id="s-n" className="input" min={1} max={24} step={1} required value={d.runs} onChange={(e) => setD({ ...d, runs: Number(e.target.value) })} />
                </div>
              </div>
              {multi && (
                <div>
                  <label className="label" htmlFor="s-e">{t('schedule.endTime')}</label>
                  <input id="s-e" className="input" type="time" required value={d.end_time ?? ''} onChange={(e) => setD({ ...d, end_time: e.target.value || null })} />
                  {d.end_time && d.end_time <= d.start_time
                    ? <p role="alert" className="mt-1 text-sm text-red-600">{t('schedule.endAfterStart')}</p>
                    : gap && <p className="mt-1 text-xs text-slate-500">{t(gap.h ? (gap.m ? 'schedule.everyHM' : 'schedule.everyH') : 'schedule.everyM', gap)}</p>}
                </div>
              )}
            </>
          )}

          {step === 2 && (
            <div className="space-y-2">
              {pv.isPending && <p className="text-sm text-slate-500">{t('common.loading')}</p>}
              {pv.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, pv.error)}</p>}
              {!!pv.data?.warnings.length && (
                <div role="alert" className="rounded-lg border border-amber-300 bg-amber-50 p-3">
                  <h3 className="mb-1 text-sm font-semibold text-amber-900">⚠ {t('schedule.warnings')}</h3>
                  <ul className="list-disc space-y-0.5 pl-5 text-sm text-amber-900">
                    {pv.data.warnings.map((w, i) => {
                      const j = byNo.get(w.job_id)
                      const who = j ? `${cluster?.name ?? ''} / ${cluster?.greenhouses.find((g) => g.no === j.greenhouse_no)?.name ?? `#${j.greenhouse_no}`}` : ''
                      const txt = warningText(w, j, who, dayHm)
                      return <li key={i}>{'raw' in txt ? txt.raw : t(txt.key, txt.params)}</li>
                    })}
                  </ul>
                </div>
              )}
              {pv.isSuccess && <ScheduleCalendar key={`${d.cluster_id}-${d.greenhouse_id}`} greenhouses={ghs} dates={dates} runsOn={runsOn} jobs={groupJobs(pv.data.items, true)} />}
            </div>
          )}

          {(save.isError || del.isError) && <p role="alert" className="text-sm text-red-600">{errorText(t, (save.error ?? del.error)!)}</p>}
          <div className="flex flex-wrap justify-end gap-2 pt-2">
            {editId && <button type="button" className="btn-ghost mr-auto text-red-700" onClick={() => setConfirmDelete(true)}>{t('common.delete')}</button>}
            {step === 0 ? <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
              : <button type="button" className="btn-ghost" onClick={() => setStep(step - 1)}>{t('schedule.back')}</button>}
            {step < 2
              ? <button className="btn-primary" disabled={!ok}>{t('schedule.next')}</button>
              : <button className="btn-primary" disabled={save.isPending || !ok}>{t('common.save')}</button>}
          </div>
          <ConfirmDialog open={confirmDelete} danger title={t('schedule.deleteConfirm')} onClose={() => setConfirmDelete(false)} onConfirm={() => del.mutate()} />
        </form>
      )}
    </Dialog>
  )
}
