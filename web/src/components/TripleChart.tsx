import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { EChart } from './EChart'
import { replayedRanges, type Point } from '../live/merge'

const COLORS = ['#2563eb', '#059669', '#d97706']
const FIELDS = ['pressure_bar', 'ec', 'ph'] as const

/**
 * Pressure / EC / pH in three stacked panels sharing one time axis. Replayed (buffered then
 * re-sent) data is shaded amber and drawn dashed.
 */
export function TripleChart({ points, min, max, className = 'h-80 w-full' }: {
  points: Point[]; min: number; max: number; className?: string
}) {
  const { t } = useTranslation()
  const labels = [`${t('cluster.pressure')} (bar)`, `${t('cluster.ec')} (mS/cm)`, t('cluster.ph')]
  const lang = labels.join()
  const option = useMemo(() => {
    const shaded = replayedRanges(points).map(([a, b]) => [{ xAxis: a }, { xAxis: b }])
    return {
      animation: false,
      tooltip: { trigger: 'axis' },
      axisPointer: { link: [{ xAxisIndex: 'all' }] },
      grid: FIELDS.map((_, i) => ({ left: 48, right: 12, top: `${7 + i * 32}%`, height: '22%' })),
      xAxis: FIELDS.map((_, i) => ({ type: 'time', gridIndex: i, min, max, axisLabel: { show: i === FIELDS.length - 1 } })),
      yAxis: FIELDS.map((_, i) => ({ type: 'value', gridIndex: i, scale: true, name: labels[i], nameTextStyle: { align: 'left' }, splitNumber: 3 })),
      series: FIELDS.flatMap((f, i) => {
        const base = { type: 'line', xAxisIndex: i, yAxisIndex: i, showSymbol: false, connectNulls: false, itemStyle: { color: COLORS[i] } }
        return [
          {
            ...base, name: labels[i], lineStyle: { width: 1.5, color: COLORS[i] },
            data: points.map((p) => [p.t, p.replayed ? null : p[f]]),
            markArea: shaded.length ? { silent: true, itemStyle: { color: 'rgba(245,158,11,0.15)' }, data: shaded } : undefined,
          },
          { ...base, name: `${labels[i]} ↺`, lineStyle: { width: 1.5, color: COLORS[i], type: 'dashed' },
            data: points.map((p) => [p.t, p.replayed ? p[f] : null]) },
        ]
      }),
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [points, min, max, lang])
  return <EChart option={option} className={className} />
}

/** Small legend for the replayed shading. */
export function ReplayedLegend() {
  const { t } = useTranslation()
  return (
    <p className="flex items-center gap-2 text-xs text-slate-500">
      <span className="inline-block h-3 w-5 rounded-sm bg-amber-500/20 ring-1 ring-amber-400" aria-hidden />
      <span>{t('jobs.replayed')} (- - -)</span>
    </p>
  )
}
