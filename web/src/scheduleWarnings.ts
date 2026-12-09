import type { PreviewJob, PreviewWarning } from './api/types'

export type WarningText = { key: string; params: Record<string, string | number> } | { raw: string }

/**
 * i18n key + params for a preview warning. "shifted" shows original → new start time
 * (pump limit); "overlap" shows when and what it collides with. Unknown job → raw server text.
 */
export function warningText(w: PreviewWarning, job: PreviewJob | undefined, who: string, maxPumps: number,
  fmt: (iso: string) => string): WarningText {
  if (!job) return { raw: w.message }
  if (w.kind === 'shifted') {
    return { key: 'schedule.shifted', params: { who, from: fmt(job.planned_start_at), to: fmt(job.start_at), n: maxPumps } }
  }
  const detail = job.conflict || w.message
  return { key: 'schedule.overlap', params: { who, at: fmt(job.start_at), detail: detail ? ` — ${detail}` : '' } }
}
