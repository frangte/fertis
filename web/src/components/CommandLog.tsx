import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { api } from '../api/client'
import { codeLabel, dateTime } from '../format'

/** Last 50 commands for a cluster; refreshed by WS cmd_ack (see live/ws.ts). */
export function CommandLog({ clusterId }: { clusterId: number }) {
  const { t } = useTranslation()
  const q = useQuery({ queryKey: ['commands', clusterId], queryFn: () => api.commands(clusterId) })
  const items = q.data?.items ?? []
  if (q.isSuccess && !items.length) return <p className="text-sm text-slate-500">{t('commands.empty')}</p>
  return (
    <div className="overflow-x-auto">
      <table className="w-full min-w-[36rem] text-left text-sm">
        <thead className="text-xs text-slate-500">
          <tr><th className="py-1 pr-3">{t('commands.sentAt')}</th><th className="pr-3">{t('commands.type')}</th>
            <th className="pr-3">{t('commands.ack')}</th><th className="pr-3">{t('commands.rtt')}</th><th>{t('commands.reason')}</th></tr>
        </thead>
        <tbody className="divide-y divide-slate-100">
          {items.map((c) => (
            <tr key={c.cmd_id}>
              <td className="py-1.5 pr-3 whitespace-nowrap">{dateTime(c.sent_at)}</td>
              <td className="pr-3">{t(`cmdType.${c.type}`, c.type)}</td>
              <td className="pr-3">
                {c.ok == null ? <span className="text-amber-700">{t('commands.waiting')}</span>
                  : c.ok ? <span className="text-emerald-700">{t('commands.ok')}</span>
                    : <span className="text-red-600">{t('commands.rejected')}</span>}
              </td>
              <td className="pr-3 tabular-nums">{c.rtt_ms != null ? `${c.rtt_ms} ms` : '—'}</td>
              <td className="text-slate-600">{c.reason ? codeLabel(t, c.reason) : ''}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
