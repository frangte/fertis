import { useTranslation } from 'react-i18next'
import type { JobState, Severity } from '../api/types'

export const jobColor: Record<JobState, string> = {
  planned: 'bg-slate-100 text-slate-700', synced: 'bg-sky-100 text-sky-800', running: 'bg-emerald-100 text-emerald-800',
  done: 'bg-emerald-600 text-white', failed: 'bg-red-100 text-red-800', missed: 'bg-amber-100 text-amber-800',
  interrupted: 'bg-orange-100 text-orange-800', cancelled: 'bg-slate-200 text-slate-600',
}
const sevColor: Record<Severity, string> = {
  critical: 'bg-red-600 text-white', high: 'bg-orange-500 text-white', medium: 'bg-amber-100 text-amber-900', low: 'bg-slate-100 text-slate-700',
}

const base = 'inline-block whitespace-nowrap rounded-full px-2 py-0.5 text-xs font-medium'

export function JobStateBadge({ state }: { state: JobState }) {
  const { t } = useTranslation()
  return <span className={`${base} ${jobColor[state] ?? jobColor.planned}`}>{t(`jobState.${state}`, state)}</span>
}

export function SeverityBadge({ severity }: { severity: Severity }) {
  const { t } = useTranslation()
  return <span className={`${base} ${sevColor[severity] ?? sevColor.low}`}>{t(`severity.${severity}`, severity)}</span>
}
