import { useMemo } from 'react'
import { EChart } from './EChart'
import { WINDOW_MS, type Point } from '../live/merge'

type Field = 'pressure_bar' | 'ec' | 'ph'

export function Sparkline({ points, field, color }: { points: Point[]; field: Field; color: string }) {
  const option = useMemo(() => {
    const now = Date.now()
    return {
      animation: false,
      grid: { left: 0, right: 0, top: 2, bottom: 2 },
      xAxis: { type: 'time', show: false, min: now - WINDOW_MS, max: now },
      yAxis: { type: 'value', show: false, scale: true },
      series: [{ type: 'line', data: points.map((p) => [p.t, p[field]]), showSymbol: false, lineStyle: { width: 1.5, color }, connectNulls: false }],
    }
  }, [points, field, color])
  return <EChart option={option} className="h-8 w-full" />
}
