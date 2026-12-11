import type { PreviewJob, PreviewWarning } from './api/types'

export type WarningText = { key: string; params: Record<string, string | number> } | { raw: string }

/**
 * i18n key + params for a preview warning: when the job runs and what it collides with.
 * Unknown job → raw server text.
 */
export function warningText(w: PreviewWarning, job: PreviewJob | undefined, who: string,
  fmt: (iso: string) => string): WarningText {
  if (!job) return { raw: w.message }
  const detail = job.conflict || w.message
  return { key: 'schedule.overlap', params: { who, at: fmt(job.start_at), detail: detail ? ` — ${detail}` : '' } }
}
