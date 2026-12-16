import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { PreviewJob } from '../api/types'
import { hm } from '../format'
import { isoWeekday } from '../scheduleWizard'

type Props = {
  greenhouses: { no: number; name: string }[]
  dates: string[] // YYYY-MM-DD, local
  runsOn: (date: string) => boolean // false = the schedule does not run that day (greyed)
  jobs: Map<number, Map<string, PreviewJob[]>> // greenhouse no → date → draft jobs
}

/** One tab per greenhouse, one column per date; each chip is a run's start–end. Scrolls sideways on phones. */
export function ScheduleCalendar({ greenhouses, dates, runsOn, jobs }: Props) {
  const { t } = useTranslation()
  const [sel, setSel] = useState(greenhouses[0]?.no)
  const cur = greenhouses.find((g) => g.no === sel) ?? greenhouses[0]
  if (!cur) return null
  const byDate = jobs.get(cur.no)
  const move = (e: React.KeyboardEvent, i: number) => {
    const n = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? greenhouses.length - 1 : -1
    if (n < 0) return
    e.preventDefault()
    const g = greenhouses[(n + greenhouses.length) % greenhouses.length]
    setSel(g.no)
    document.getElementById(`cal-tab-${g.no}`)?.focus()
  }

  return (
    <div>
      <div role="tablist" aria-label={t('schedule.greenhouse')} className="-mx-1 flex gap-1 overflow-x-auto px-1 pb-2">
        {greenhouses.map((g, i) => (
          <button key={g.no} id={`cal-tab-${g.no}`} type="button" role="tab" aria-selected={g.no === cur.no} aria-controls="cal-panel"
            tabIndex={g.no === cur.no ? 0 : -1} onClick={() => setSel(g.no)} onKeyDown={(e) => move(e, i)}
            className={`min-h-11 shrink-0 rounded-xl border px-3 text-sm sm:min-h-9 ${g.no === cur.no ? 'border-emerald-600 bg-emerald-50 font-semibold text-emerald-800' : 'border-slate-300'}`}>
            {g.name}
          </button>
        ))}
      </div>
      <div id="cal-panel" role="tabpanel" aria-labelledby={`cal-tab-${cur.no}`} tabIndex={0} className="overflow-x-auto rounded-lg border border-slate-200">
        <div className="grid w-max min-w-full" style={{ gridTemplateColumns: `repeat(${dates.length}, minmax(6.5rem, 1fr))` }}>
          {dates.map((d) => {
            const items = byDate?.get(d) ?? []
            const [, mo, da] = d.split('-')
            return (
              <div key={d} className={`min-h-20 space-y-1 border-r border-slate-100 p-1.5 last:border-r-0 ${runsOn(d) ? '' : 'bg-slate-50 text-slate-400'}`}>
                <div className="text-xs font-semibold">{da}/{mo} <span className="font-normal">{t(`weekday.${isoWeekday(d)}`)}</span></div>
                {items.map((j) => {
                  const moved = j.shifted || !!j.conflict
                  return (
                    <div key={j.id} className={`rounded-md px-1.5 py-1 text-xs tabular-nums ${moved ? 'bg-amber-100 text-amber-900' : 'bg-emerald-50 text-emerald-900'}`}>
                      {hm(j.start_at)}–{hm(j.end_at)}
                      {moved && <span className="block text-[11px]">{t('schedule.shiftedShort', { from: hm(j.planned_start_at) })}</span>}
                    </div>
                  )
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
