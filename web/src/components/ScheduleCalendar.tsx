import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { PreviewJob } from '../api/types'
import { hm } from '../format'
import { isoWeekday, ymd } from '../scheduleWizard'
import { jobColor } from './Badge'

type Props = {
  greenhouses: { id: number; name: string }[]
  dates: string[] // YYYY-MM-DD, local
  jobs: Map<number, Map<string, PreviewJob[]>> // greenhouse id → date → jobs
  runsOn?: (date: string) => boolean // false = the schedule does not run that day (greyed)
  onPick?: (job: PreviewJob) => void // makes schedule chips buttons
}

/** One tab per greenhouse, one column per date; each chip is a run's start–end. Scrolls sideways on phones. */
export function ScheduleCalendar({ greenhouses, dates, jobs, runsOn, onPick }: Props) {
  const { t } = useTranslation()
  const uid = useId() // the page and the wizard can both show a calendar
  const [sel, setSel] = useState(greenhouses[0]?.id)
  const cur = greenhouses.find((g) => g.id === sel) ?? greenhouses[0]
  if (!cur) return null
  const byDate = jobs.get(cur.id)
  const today = ymd(new Date())
  const move = (e: React.KeyboardEvent, i: number) => {
    const n = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? greenhouses.length - 1 : -1
    if (n < 0) return
    e.preventDefault()
    const g = greenhouses[(n + greenhouses.length) % greenhouses.length]
    setSel(g.id)
    document.getElementById(`${uid}-tab-${g.id}`)?.focus()
  }

  return (
    <div>
      <div role="tablist" aria-label={t('schedule.greenhouse')} className="-mx-1 flex gap-1 overflow-x-auto px-1 pb-2">
        {greenhouses.map((g, i) => (
          <button key={g.id} id={`${uid}-tab-${g.id}`} type="button" role="tab" aria-selected={g.id === cur.id} aria-controls={`${uid}-panel`}
            tabIndex={g.id === cur.id ? 0 : -1} onClick={() => setSel(g.id)} onKeyDown={(e) => move(e, i)}
            className={`min-h-11 shrink-0 rounded-xl border px-3 text-sm sm:min-h-9 ${g.id === cur.id ? 'border-emerald-600 bg-emerald-50 font-semibold text-emerald-800' : 'border-slate-300'}`}>
            {g.name}
          </button>
        ))}
      </div>
      <div id={`${uid}-panel`} role="tabpanel" aria-labelledby={`${uid}-tab-${cur.id}`} tabIndex={0} className="overflow-x-auto rounded-lg border border-slate-200">
        <div className="grid w-max min-w-full" style={{ gridTemplateColumns: `repeat(${dates.length}, minmax(6.5rem, 1fr))` }}>
          {dates.map((d) => {
            const items = byDate?.get(d) ?? []
            const [, mo, da] = d.split('-')
            const off = runsOn && !runsOn(d)
            return (
              <div key={d} className={`min-h-20 space-y-1 border-r border-slate-100 p-1.5 last:border-r-0 ${off ? 'bg-slate-50 text-slate-400' : d === today ? 'bg-emerald-50/50' : ''}`}>
                <div className={`text-xs font-semibold ${d === today ? 'text-emerald-700' : ''}`} aria-current={d === today ? 'date' : undefined}>
                  {da}/{mo} <span className="font-normal">{t(`weekday.${isoWeekday(d)}`)}</span>
                </div>
                {items.map((j) => {
                  const future = j.state === 'planned' || j.state === 'synced'
                  // amber = pushed back by another schedule; waiting for a sibling greenhouse of the same run is normal
                  const color = future ? (j.conflict ? 'bg-amber-100 text-amber-900' : 'bg-white text-emerald-900 ring-1 ring-inset ring-emerald-200') : jobColor[j.state]
                  const body = (
                    <>
                      {future ? <>{hm(j.start_at)}–{hm(j.end_at)}</> : <>{hm(j.started_at ?? j.start_at)}–{hm(j.ended_at ?? j.end_at)}</>}
                      {!future && <span className="block text-[11px]">{t(`jobState.${j.state}`, j.state)}</span>}
                      {future && j.shifted && <span className="block text-[11px]">{t('schedule.shiftedShort', { from: hm(j.planned_start_at) })}</span>}
                    </>
                  )
                  const cls = `block w-full rounded-md px-1.5 py-1 text-left text-xs tabular-nums ${color}`
                  return onPick && j.schedule_id != null
                    ? <button key={j.id} type="button" className={`${cls} hover:ring-2 hover:ring-emerald-600`} onClick={() => onPick(j)}>{body}</button>
                    : <div key={j.id} className={cls}>{body}</div>
                })}
                {!items.length && <div>—</div>}
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )
}
