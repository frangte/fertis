import { useTranslation } from 'react-i18next'
import type { CommandResult } from '../api/types'
import { codeLabel, errorText } from '../format'

/** One-line outcome of a command REST call: sending / acked (RTT) / rejected (reason) / no ack / HTTP error. */
export function CmdOutcome({ pending, error, result }: { pending?: boolean; error?: Error | null; result?: CommandResult }) {
  const { t } = useTranslation()
  let text = '', cls = 'text-slate-600'
  if (pending) text = t('control.sending')
  else if (error) { text = errorText(t, error); cls = 'text-red-600' }
  else if (result) {
    if (!result.ack) { text = t('control.noAck'); cls = 'text-amber-700' }
    else if (result.ack.ok) { text = t('control.ackOk', { ms: result.ack.rtt_ms }); cls = 'text-emerald-700' }
    else { text = t('control.rejected', { reason: codeLabel(t, result.ack.reason) }); cls = 'text-red-600' }
  }
  if (!text) return null
  return <span role="status" className={`text-sm ${cls}`}>{text}</span>
}
