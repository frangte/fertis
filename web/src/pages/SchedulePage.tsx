import { useMemo, useState, type FormEvent, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import type { Cluster, PreviewJob, PreviewWarning, Recipe, Schedule } from '../api/types'
import { FarmSelect, useFarm } from '../components/FarmSelect'
import { Dialog } from '../components/Dialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Icon } from '../components/Icon'
import { useMe } from '../components/useMe'
import { dayHm, errorText, hm } from '../format'
import { warningText } from '../scheduleWarnings'
import { useSubscription } from '../live/ws'
import { ScheduleCalendar } from '../components/ScheduleCalendar'
import { jobColor } from '../components/Badge'
import { dateRange, defaultValidity, groupJobs, isoWeekday, nextRunDay, notOver, previewRange, runTimes, spacing, weekRange, ymd } from '../scheduleWizard'

const DAYS = [1, 2, 3, 4, 5, 6, 7]
const hhmm = (s: string) => s.slice(0, 5) // server may send HH:MM:SS
const dm = (date: string) => `${date.slice(8, 10)}/${date.slice(5, 7)}`
const timesOf = (s: Pick<Schedule, 'start_time' | 'end_time' | 'runs'>) => runTimes(hhmm(s.start_time), s.end_time && hhmm(s.end_time), s.runs)
// weekRange gives the same strings all day, so the query key is stable
const previewQuery = (farmId: number | undefined, range: { from: string; to: string }) =>
  ({ queryKey: ['preview', farmId, range.from], queryFn: () => api.preview(farmId!, range), enabled: !!farmId, refetchInterval: 60_000 })
const chip = (on: boolean) => `flex min-h-11 cursor-pointer items-center justify-center rounded-xl border px-3 text-sm transition has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-emerald-600 sm:min-h-9 ${on ? 'border-emerald-600 bg-emerald-50 font-semibold text-emerald-800' : 'border-slate-300 bg-white text-slate-700 hover:bg-slate-50'}`

export function SchedulePage() {
  const { t } = useTranslation()
  const { canWrite } = useMe()
  const { farm } = useFarm()
  const fid = farm?.id
  const qc = useQueryClient()
  useSubscription(fid ? { farm_id: fid } : null) // job_update → preview refresh
  const ov = useQuery({ queryKey: ['overview', fid], queryFn: () => api.overview(fid!), enabled: !!fid })
  const schedules = useQuery({ queryKey: ['schedules', fid], queryFn: () => api.schedules(fid!), enabled: !!fid })
  const recipes = useQuery({ queryKey: ['recipes', fid], queryFn: () => api.recipes(fid!), enabled: !!fid })
  const week = useQuery(previewQuery(fid, weekRange()))
  const [editing, setEditing] = useState<Schedule | 'new' | null>(null)
  const [onlyCluster, setOnlyCluster] = useState(0)
  const toggle = useMutation({
    mutationFn: (s: Schedule) => api.updateSchedule(s.id, { enabled: !s.enabled }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['schedules'] }); qc.invalidateQueries({ queryKey: ['preview'] }) },
  })

  const clusters = ov.data?.clusters.map((c) => c.cluster) ?? []
  const recipeById = useMemo(() => new Map(recipes.data?.items.map((r) => [r.id, r])), [recipes.data])
  const where = (s: Schedule) => {
    const c = clusters.find((x) => x.id === s.cluster_id)
    const gh = s.greenhouse_id == null ? t('schedule.allGreenhouses') : c?.greenhouses.find((g) => g.id === s.greenhouse_id)?.name ?? '?'
    return clusters.length > 1 ? `${gh} · ${c?.name ?? ''}` : gh
  }
  const list = (schedules.data?.items ?? [])
    .filter((s) => !onlyCluster || s.cluster_id === onlyCluster)
    .sort((a, b) => Number(b.enabled) - Number(a.enabled) || a.start_time.localeCompare(b.start_time) || where(a).localeCompare(where(b)))
  const add = () => setEditing('new')

  return (
    <div className="space-y-5">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-bold">{t('schedule.title')}</h1>
          <p className="text-sm text-slate-500">{t('schedule.subtitle')}</p>
        </div>
        {canWrite && !!list.length && <button className="btn-primary shrink-0" onClick={add}>+ {t('schedule.add')}</button>}
      </div>
      <FarmSelect />

      {clusters.length > 1 && (
        <div role="radiogroup" aria-label={t('schedule.cluster')} className="-mx-1 flex gap-1.5 overflow-x-auto px-1">
          {[{ id: 0, name: t('schedule.allClusters') }, ...clusters].map((c) => (
            <label key={c.id} className={`${chip(onlyCluster === c.id)} shrink-0 rounded-full`}>
              <input type="radio" name="only-cluster" className="sr-only" checked={onlyCluster === c.id} onChange={() => setOnlyCluster(c.id)} />
              {c.name}
            </label>
          ))}
        </div>
      )}

      <section className="space-y-2" aria-labelledby="s-list">
        <h2 id="s-list" className="px-1 text-sm font-semibold text-slate-500">
          {t('schedule.list')}{!!list.length && <span className="font-normal"> · {list.length}</span>}
        </h2>
        {schedules.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, schedules.error)}</p>}
        {toggle.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, toggle.error)}</p>}
        {ov.isSuccess && !clusters.length && <p className="card text-slate-500">{t('schedule.noClusters')}</p>}
        {schedules.isSuccess && !list.length && clusters.length > 0 && (
          <div className="card flex flex-col items-center gap-2 py-8 text-center">
            <span className="mb-1 grid h-14 w-14 place-items-center rounded-full bg-emerald-50 text-emerald-700"><Icon name="calendar" className="h-7 w-7" /></span>
            <p className="font-semibold">{t('schedule.empty')}</p>
            <p className="max-w-xs text-sm text-slate-500">{t('schedule.emptyHint')}</p>
            {canWrite && <button className="btn-primary mt-2" onClick={add}>+ {t('schedule.addFirst')}</button>}
          </div>
        )}
        {list.map((s) => (
          <ScheduleCard key={s.id} s={s} where={where(s)} recipe={recipeById.get(s.recipe_id)?.name ?? `#${s.recipe_id}`}
            day={s.greenhouse_id == null ? nextRunDay(week.data?.items ?? [], s.id) : null}
            ghs={clusters.find((c) => c.id === s.cluster_id)?.greenhouses ?? []}
            onEdit={canWrite ? () => setEditing(s) : undefined}
            onToggle={canWrite ? () => toggle.mutate(s) : undefined} busy={toggle.isPending && toggle.variables?.id === s.id} />
        ))}
      </section>

      {fid && !!schedules.data?.items.length && (
        <WeekSection farmId={fid} clusters={clusters.filter((c) => !onlyCluster || c.id === onlyCluster)}
          onPick={canWrite ? (j) => { const s = schedules.data?.items.find((x) => x.id === j.schedule_id); if (s) setEditing(s) } : undefined} />
      )}

      <ScheduleDialog schedule={editing} clusters={clusters} recipes={recipes.data?.items ?? []} onClose={() => setEditing(null)} />
    </div>
  )
}

/** One schedule as the farmer reads it: where, which recipe, the exact run times, which days, until when. */
function ScheduleCard({ s, where, recipe, day, ghs, onEdit, onToggle, busy }: {
  s: Schedule; where: string; recipe: string; day: RunDay | null; ghs: Cluster['greenhouses']; onEdit?: () => void; onToggle?: () => void; busy: boolean
}) {
  const { t } = useTranslation()
  const today = ymd(new Date())
  const status = !s.enabled ? 'paused' : s.valid_to && s.valid_to < today ? 'expired' : s.valid_from && s.valid_from > today ? 'upcoming' : 'active'
  const pill = { active: 'bg-emerald-100 text-emerald-800', paused: 'bg-slate-100 text-slate-600', expired: 'bg-amber-100 text-amber-900', upcoming: 'bg-sky-100 text-sky-800' }[status]
  const gap = s.end_time && spacing(hhmm(s.start_time), hhmm(s.end_time), s.runs)
  const dim = status === 'paused' || status === 'expired'
  return (
    <article className="card space-y-3">
      <div className={`space-y-3 ${dim ? 'opacity-60' : ''}`}>
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            <h3 className="font-semibold">{where}</h3>
            <p className="text-sm text-slate-500">{t('schedule.recipe')}: <span className="font-medium text-slate-700">{recipe}</span></p>
          </div>
          <span className={`pill text-xs ${pill}`}>{t(`schedule.status.${status}`, { d: s.valid_from && dm(s.valid_from) })}</span>
        </div>
        <div>
          <p className="mb-1.5 text-xs text-slate-500">
            {s.runs > 1 ? t('schedule.runsPerDay', { n: s.runs }) : t('schedule.oncePerDay')}
            {gap && <> · {gapText(t, gap)}</>}
          </p>
          <ul className="flex flex-wrap gap-1.5" aria-label={t('schedule.times')}>
            {timesOf(s).map((x) => <li key={x} className="rounded-lg bg-emerald-50 px-2 py-1 text-sm font-semibold tabular-nums text-emerald-900 ring-1 ring-inset ring-emerald-200">{x}</li>)}
          </ul>
        </div>
        {day && <GhStarts day={day} ghs={ghs} />}
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-slate-600">
          <Weekdays days={s.days_of_week} />
          <span aria-hidden className="text-slate-300">•</span>
          <span>{validityText(t, s.valid_from, s.valid_to)}</span>
        </div>
      </div>
      {(onToggle || onEdit) && (
        <div className="-mx-4 flex items-center gap-2 border-t border-slate-100 px-4 pt-3">
          {onToggle && <Switch checked={s.enabled} disabled={busy} onChange={onToggle} label={t(s.enabled ? 'schedule.on' : 'schedule.off')} />}
          {onEdit && <button type="button" data-edit className="btn-ghost ml-auto" onClick={onEdit}>{t('common.edit')}</button>}
        </div>
      )}
    </article>
  )
}

type RunDay = NonNullable<ReturnType<typeof nextRunDay>>

/** An all-greenhouse schedule's next run day: when each greenhouse actually starts (they take turns on the cluster). */
function GhStarts({ day, ghs }: { day: RunDay; ghs: Cluster['greenhouses'] }) {
  const { t } = useTranslation()
  const cols = ghs.filter((g) => day.runs.some((r) => r.byGh.has(g.id)))
  return (
    <div>
      <p className="mb-1.5 text-xs text-slate-500">{t('schedule.ghStarts', { d: day.date === ymd(new Date()) ? t('schedule.today') : dm(day.date) })}</p>
      <div className="overflow-x-auto">
        <table className="text-sm tabular-nums">
          <thead>
            <tr className="text-xs text-slate-500">
              <th scope="col" className="py-1 pr-3 text-left font-normal">{t('schedule.runAt')}</th>
              {cols.map((g) => <th key={g.id} scope="col" className="px-1 py-1 text-left font-medium">{g.name}</th>)}
            </tr>
          </thead>
          <tbody>
            {day.runs.map((r) => (
              <tr key={r.at} className="border-t border-slate-100">
                <th scope="row" className="py-1 pr-3 text-left font-normal text-slate-500">{hm(r.at)}</th>
                {cols.map((g) => {
                  const j = r.byGh.get(g.id)
                  if (!j) return <td key={g.id} className="px-1 py-1 text-slate-300">—</td>
                  const over = !notOver(j)
                  // amber = pushed back by another schedule; a finished run shows its real start in its state's color
                  const cls = over ? `rounded-md ${jobColor[j.state]}` : j.conflict ? 'text-amber-700' : 'text-emerald-900'
                  return (
                    <td key={g.id} className="px-1 py-0.5">
                      <span className={`inline-block px-1.5 py-0.5 font-semibold ${cls}`}>
                        {/* ~ = not started yet and pushed back: it starts as soon as the one before really ends */}
                        {!j.started_at && j.shifted && '~'}{hm(j.started_at ?? j.start_at)}{over && <span className="sr-only"> · {t(`jobState.${j.state}`, j.state)}</span>}
                      </span>
                    </td>
                  )
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="mt-1 text-xs text-slate-500">{t('schedule.chainHint')}</p>
    </div>
  )
}

function Switch({ checked, disabled, onChange, label }: { checked: boolean; disabled?: boolean; onChange: () => void; label: string }) {
  return (
    <label className="flex min-h-11 cursor-pointer items-center gap-2.5 text-sm font-medium text-slate-700 sm:min-h-9">
      <input type="checkbox" role="switch" className="peer sr-only" checked={checked} disabled={disabled} onChange={onChange} />
      <span aria-hidden className="relative h-6 w-11 shrink-0 rounded-full bg-slate-300 transition peer-checked:bg-emerald-600 peer-focus-visible:outline-2 peer-focus-visible:outline-offset-2 peer-focus-visible:outline-emerald-600 peer-disabled:opacity-50 after:absolute after:left-0.5 after:top-0.5 after:h-5 after:w-5 after:rounded-full after:bg-white after:shadow after:transition peer-checked:after:translate-x-5" />
      {label}
    </label>
  )
}

function Weekdays({ days }: { days: number[] }) {
  const { t } = useTranslation()
  if (days.length === 7) return <span className="font-medium">{t('schedule.everyDay')}</span>
  return (
    <span className="flex gap-0.5" role="img" aria-label={days.map((x) => t(`weekday.${x}`)).join(', ')}>
      {DAYS.map((x) => (
        <span key={x} className={`grid h-6 w-7 place-items-center rounded-md text-[11px] font-semibold ${days.includes(x) ? 'bg-emerald-600 text-white' : 'bg-slate-100 text-slate-400'}`}>{t(`weekday.${x}`)}</span>
      ))}
    </span>
  )
}

type T = ReturnType<typeof useTranslation>['t']
const gapText = (t: T, g: { h: number; m: number }) => t(g.h ? (g.m ? 'schedule.everyHM' : 'schedule.everyH') : 'schedule.everyM', g)
const validityText = (t: T, from: string | null, to: string | null) =>
  from && to ? `${dm(from)} → ${dm(to)}` : to ? t('schedule.until', { d: dm(to) }) : from ? t('schedule.from', { d: dm(from) }) : t('schedule.noEnd')

function Warnings({ warnings, text }: { warnings: PreviewWarning[]; text: (w: PreviewWarning) => ReactNode }) {
  const { t } = useTranslation()
  if (!warnings.length) return null
  return (
    <div role="alert" className="rounded-xl border border-amber-300 bg-amber-50 p-3">
      <h3 className="mb-1 text-sm font-semibold text-amber-900">⚠ {t('schedule.warnings')}</h3>
      <ul className="list-disc space-y-0.5 pl-5 text-sm text-amber-900">
        {warnings.map((w, i) => <li key={i}>{text(w)}</li>)}
      </ul>
    </div>
  )
}

/** A week as a calendar, one tab per greenhouse: the next 7 days, or the last 7 as a log of how each run went. */
function WeekSection({ farmId, clusters, onPick }: { farmId: number; clusters: Cluster[]; onPick?: (j: PreviewJob) => void }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [past, setPast] = useState(false)
  const range = weekRange(new Date(), past)
  const q = useQuery(previewQuery(farmId, range))
  const pick = past ? (j: PreviewJob) => navigate(`/jobs/${encodeURIComponent(j.id)}`) : onPick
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
    <section className="card space-y-3" aria-labelledby="s-week">
      <div className="flex flex-wrap items-start gap-2">
        <div className="min-w-0 flex-1">
          <h2 id="s-week" className="font-semibold">{t(past ? 'schedule.pastWeek' : 'schedule.week')}</h2>
          {pick && !!items.length && <p className="text-xs text-slate-500">{t(past ? 'schedule.pastHint' : 'schedule.weekHint')}</p>}
        </div>
        <div role="radiogroup" aria-labelledby="s-week" className="grid grid-cols-2 gap-1 rounded-xl bg-slate-100 p-1">
          {[false, true].map((p) => (
            <label key={String(p)} className={`flex min-h-10 cursor-pointer items-center justify-center rounded-lg px-3 text-sm transition has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-emerald-600 sm:min-h-8 ${past === p ? 'bg-white font-semibold text-emerald-800 shadow-sm' : 'text-slate-600'}`}>
              <input type="radio" name="s-week-range" className="sr-only" checked={past === p} onChange={() => setPast(p)} />
              {t(p ? 'schedule.tabPast' : 'schedule.tabNext')}
            </label>
          ))}
        </div>
      </div>
      {q.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, q.error)}</p>}
      <Warnings warnings={q.data?.warnings ?? []} text={(w) => {
        const j = byId.get(w.job_id)
        const txt = warningText(w, j, j ? who(j.cluster_id, j.greenhouse_no) : '', dayHm)
        return 'raw' in txt ? txt.raw : t(txt.key, txt.params)
      }} />
      {q.isSuccess && !items.length && <p className="text-sm text-slate-500">{t(past ? 'schedule.pastEmpty' : 'schedule.previewEmpty')}</p>}
      {q.isSuccess && !!items.length && <ScheduleCalendar greenhouses={ghs} dates={dates} jobs={jobs} onPick={pick} />}
    </section>
  )
}

type Draft = Omit<Schedule, 'id'>
const STEPS = ['schedule.step.where', 'schedule.step.when', 'schedule.step.check'] as const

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
  const recipe = recipes.find((r) => r.id === d?.recipe_id)
  const set = (p: Partial<Draft>) => d && setD({ ...d, ...p })
  const toggleDay = (day: number) => d && set({ days_of_week: d.days_of_week.includes(day) ? d.days_of_week.filter((x) => x !== day) : [...d.days_of_week, day].sort() })

  const badRange = !!(d?.valid_from && d.valid_to && d.valid_from > d.valid_to)
  const multi = !!d && d.runs > 1
  const times = d ? runTimes(d.start_time, d.end_time, d.runs) : []
  const gap = d && spacing(d.start_time, d.end_time, d.runs)
  const okWhere = !!d && !!d.cluster_id && !!d.recipe_id
  const okWhen = !!d && !!d.start_time && Number.isInteger(d.runs) && d.runs >= 1 && d.runs <= 24 && d.days_of_week.length > 0 && !badRange && (!multi || times.length > 0)
  const reach = [true, okWhere, okWhere && okWhen] // a step is open once every step before it is valid
  const ok = [okWhere, okWhen, okWhere && okWhen][step]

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
  const ghName = d?.greenhouse_id == null ? t('schedule.allGreenhouses') : cluster?.greenhouses.find((g) => g.id === d.greenhouse_id)?.name ?? '?'

  return (
    <Dialog open={open} onClose={onClose} title={t(schedule === 'new' ? 'schedule.add' : 'schedule.edit')}>
      {d && (
        <form onSubmit={submit} className="space-y-4">
          <ol className="flex items-center gap-2" aria-label={t('schedule.steps')}>
            {STEPS.map((k, i) => (
              <li key={k} className="flex flex-1 items-center gap-2 last:flex-none" aria-current={i === step ? 'step' : undefined}>
                <button type="button" disabled={i === step || !reach[i]} onClick={() => setStep(i)}
                  className="flex shrink-0 items-center gap-1.5 rounded-full py-1 pr-1 focus-visible:outline-2 focus-visible:outline-emerald-600 enabled:hover:text-emerald-800">
                  <span className={`grid h-7 w-7 place-items-center rounded-full text-sm font-semibold ${i === step ? 'bg-emerald-700 text-white ring-4 ring-emerald-100' : i < step ? 'bg-emerald-600 text-white' : 'bg-slate-100 text-slate-500'}`}>
                    {i < step ? '✓' : i + 1}
                  </span>
                  <span className={`text-sm ${i === step ? 'font-semibold text-slate-900' : 'text-slate-500'}`}>{t(k)}</span>
                </button>
                {i < STEPS.length - 1 && <span aria-hidden className={`h-0.5 min-w-3 flex-1 rounded ${i < step ? 'bg-emerald-600' : 'bg-slate-200'}`} />}
              </li>
            ))}
          </ol>

          {step === 0 && (
            <>
              {clusters.length > 1 && (
                <Choices legend={t('schedule.cluster')} name="s-c" value={d.cluster_id} onChange={(v) => set({ cluster_id: v, greenhouse_id: null })}
                  options={clusters.map((c) => ({ value: c.id, label: c.name }))} />
              )}
              <Choices legend={t('schedule.greenhouse')} name="s-g" value={d.greenhouse_id ?? 0} onChange={(v) => set({ greenhouse_id: v || null })}
                options={[{ value: 0, label: t('schedule.allGreenhouses') }, ...(cluster?.greenhouses ?? []).map((g) => ({ value: g.id, label: g.enabled ? g.name : `${g.name} (${t('schedule.ghOff')})` }))]}
                hint={d.greenhouse_id == null ? t('schedule.allHint') : undefined} />
              <div>
                <label className="label" htmlFor="s-r">{t('schedule.recipe')}</label>
                {recipes.length
                  ? <select id="s-r" className="input" value={d.recipe_id} onChange={(e) => set({ recipe_id: Number(e.target.value) })}>
                      {recipes.map((r) => <option key={r.id} value={r.id}>{r.name}</option>)}
                    </select>
                  : <p className="rounded-xl bg-amber-50 p-3 text-sm text-amber-900">{t('schedule.noRecipes')} <Link to="/recipes" className="font-semibold underline">{t('nav.recipes')} →</Link></p>}
              </div>
            </>
          )}

          {step === 1 && (
            <>
              <fieldset>
                <legend className="label">{t('schedule.howOften')}</legend>
                <div className="grid grid-cols-2 gap-1 rounded-xl bg-slate-100 p-1">
                  {[false, true].map((m) => (
                    <label key={String(m)} className={`flex min-h-10 cursor-pointer items-center justify-center rounded-lg text-sm transition has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-emerald-600 sm:min-h-8 ${multi === m ? 'bg-white font-semibold text-emerald-800 shadow-sm' : 'text-slate-600'}`}>
                      <input type="radio" name="s-mode" className="sr-only" checked={multi === m}
                        onChange={() => set(m ? { runs: 4, end_time: d.end_time && d.end_time > d.start_time ? d.end_time : '17:00' } : { runs: 1 })} />
                      {t(m ? 'schedule.multi' : 'schedule.once')}
                    </label>
                  ))}
                </div>
              </fieldset>

              {!multi ? (
                <div>
                  <label className="label" htmlFor="s-t">{t('schedule.time')}</label>
                  <input id="s-t" className="input" type="time" required value={d.start_time} onChange={(e) => set({ start_time: e.target.value })} />
                </div>
              ) : (
                <div className="space-y-3 rounded-xl border border-slate-200 p-3">
                  <div className="grid grid-cols-2 gap-2">
                    <div>
                      <label className="label" htmlFor="s-t">{t('schedule.firstRun')}</label>
                      <input id="s-t" className="input" type="time" required value={d.start_time} onChange={(e) => set({ start_time: e.target.value })} />
                    </div>
                    <div>
                      <label className="label" htmlFor="s-e">{t('schedule.lastRun')}</label>
                      <input id="s-e" className="input" type="time" required value={d.end_time ?? ''} onChange={(e) => set({ end_time: e.target.value || null })} />
                    </div>
                  </div>
                  <div className="flex items-center justify-between gap-3">
                    <span className="label mb-0" id="s-n-l">{t('schedule.runs')}</span>
                    <div className="flex items-center gap-1" role="group" aria-labelledby="s-n-l">
                      <button type="button" className="btn-ghost w-11 px-0 sm:w-9" aria-label={t('schedule.fewer')} disabled={d.runs <= 2} onClick={() => set({ runs: d.runs - 1 })}>−</button>
                      <output className="w-10 text-center text-lg font-semibold tabular-nums" aria-live="polite">{d.runs}</output>
                      <button type="button" className="btn-ghost w-11 px-0 sm:w-9" aria-label={t('schedule.more')} disabled={d.runs >= 24} onClick={() => set({ runs: d.runs + 1 })}>+</button>
                    </div>
                  </div>
                  {times.length
                    ? <div>
                        <p className="mb-1.5 text-xs text-slate-500">{t('schedule.willRun', { n: times.length })}{gap && <> · {gapText(t, gap)}</>}</p>
                        <ul className="flex flex-wrap gap-1.5">{times.map((x) => <li key={x} className="rounded-lg bg-emerald-50 px-2 py-1 text-sm font-semibold tabular-nums text-emerald-900 ring-1 ring-inset ring-emerald-200">{x}</li>)}</ul>
                      </div>
                    : <p role="alert" className="text-sm text-red-600">{t('schedule.endAfterStart')}</p>}
                </div>
              )}

              <fieldset>
                <legend className="label">{t('schedule.days')}</legend>
                <div className="grid grid-cols-7 gap-1">
                  {DAYS.map((day) => (
                    <label key={day} className={`${chip(d.days_of_week.includes(day))} px-0`}>
                      <input type="checkbox" className="sr-only" checked={d.days_of_week.includes(day)} onChange={() => toggleDay(day)} />
                      {t(`weekday.${day}`)}
                    </label>
                  ))}
                </div>
                {!d.days_of_week.length && <p role="alert" className="mt-1 text-sm text-red-600">{t('schedule.pickDay')}</p>}
              </fieldset>

              <fieldset>
                <legend className="label">{t('schedule.validity')}</legend>
                <div className="grid grid-cols-2 gap-2">
                  <div>
                    <label className="mb-1 block text-xs text-slate-500" htmlFor="s-vf">{t('schedule.validFrom')}</label>
                    <input id="s-vf" className="input" type="date" value={d.valid_from ?? ''} onChange={(e) => set({ valid_from: e.target.value || null })} />
                  </div>
                  <div>
                    <label className="mb-1 block text-xs text-slate-500" htmlFor="s-vt">{t('schedule.validTo')}</label>
                    <input id="s-vt" className="input" type="date" value={d.valid_to ?? ''} onChange={(e) => set({ valid_to: e.target.value || null })} />
                  </div>
                </div>
                {badRange
                  ? <p role="alert" className="mt-1 text-sm text-red-600">{t('schedule.badRange')}</p>
                  : <p className="mt-1 text-xs text-slate-500">{d.valid_to ? t('schedule.stopsAfter', { d: dm(d.valid_to) }) : t('schedule.noEndHint')}</p>}
              </fieldset>
            </>
          )}

          {step === 2 && (
            <div className="space-y-3">
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 rounded-xl bg-slate-50 p-4 text-sm ring-1 ring-inset ring-slate-200">
                <dt className="text-slate-500">{t('schedule.greenhouse')}</dt>
                <dd className="font-medium">{ghName}{clusters.length > 1 && <span className="text-slate-500"> · {cluster?.name}</span>}</dd>
                <dt className="text-slate-500">{t('schedule.recipe')}</dt>
                <dd className="font-medium">{recipe?.name ?? `#${d.recipe_id}`}</dd>
                <dt className="text-slate-500">{t('schedule.times')}</dt>
                <dd className="flex flex-wrap gap-1">{times.map((x) => <span key={x} className="rounded-md bg-white px-1.5 font-semibold tabular-nums ring-1 ring-inset ring-slate-200">{x}</span>)}</dd>
                <dt className="text-slate-500">{t('schedule.daysShort')}</dt>
                <dd><Weekdays days={d.days_of_week} /></dd>
                <dt className="text-slate-500">{t('schedule.validity')}</dt>
                <dd className="font-medium">{validityText(t, d.valid_from, d.valid_to)}</dd>
              </dl>
              {!d.enabled && <p className="text-sm text-slate-500">{t('schedule.pausedNote')}</p>}
              {pv.isPending && <p className="text-sm text-slate-500">{t('common.loading')}</p>}
              {pv.isError && <p role="alert" className="text-sm text-red-600">{errorText(t, pv.error)}</p>}
              <Warnings warnings={pv.data?.warnings ?? []} text={(w) => {
                const j = byNo.get(w.job_id)
                const who = j ? `${cluster?.name ?? ''} / ${cluster?.greenhouses.find((g) => g.no === j.greenhouse_no)?.name ?? `#${j.greenhouse_no}`}` : ''
                const txt = warningText(w, j, who, dayHm)
                return 'raw' in txt ? txt.raw : t(txt.key, txt.params)
              }} />
              {pv.isSuccess && (
                <div>
                  <h3 className="mb-1.5 text-sm font-semibold">{t('schedule.previewTitle')}</h3>
                  <ScheduleCalendar key={`${d.cluster_id}-${d.greenhouse_id}`} greenhouses={ghs} dates={dates} runsOn={runsOn} jobs={groupJobs(pv.data.items, true)} />
                </div>
              )}
            </div>
          )}

          {(save.isError || del.isError) && <p role="alert" className="text-sm text-red-600">{errorText(t, (save.error ?? del.error)!)}</p>}
          <div className="flex flex-wrap justify-end gap-2 border-t border-slate-100 pt-4">
            {editId && <button type="button" className="btn-ghost mr-auto text-red-700" onClick={() => setConfirmDelete(true)}>{t('common.delete')}</button>}
            {step === 0 ? <button type="button" className="btn-ghost" onClick={onClose}>{t('common.cancel')}</button>
              : <button type="button" className="btn-ghost" onClick={() => setStep(step - 1)}>{t('schedule.back')}</button>}
            {step < 2
              ? <button className="btn-primary" disabled={!ok}>{t('schedule.next')}</button>
              : <button className="btn-primary" disabled={save.isPending || !ok}>{t(editId ? 'common.save' : 'schedule.create')}</button>}
          </div>
          <ConfirmDialog open={confirmDelete} danger title={t('schedule.deleteConfirm')} onClose={() => setConfirmDelete(false)} onConfirm={() => del.mutate()} />
        </form>
      )}
    </Dialog>
  )
}

/** Radio buttons as tappable chips: few options, one tap, all visible. */
function Choices({ legend, name, value, options, onChange, hint }: { legend: string; name: string; value: number; options: { value: number; label: string }[]; onChange: (v: number) => void; hint?: string }) {
  return (
    <fieldset>
      <legend className="label">{legend}</legend>
      <div className="flex flex-wrap gap-1.5">
        {options.map((o) => (
          <label key={o.value} className={chip(value === o.value)}>
            <input type="radio" name={name} className="sr-only" checked={value === o.value} onChange={() => onChange(o.value)} />
            {o.label}
          </label>
        ))}
      </div>
      {hint && <p className="mt-1.5 text-xs text-slate-500">{hint}</p>}
    </fieldset>
  )
}
