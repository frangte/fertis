import { useEffect, useRef } from 'react'
import * as echarts from 'echarts/core'
import { LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent, LegendComponent, MarkAreaComponent, AxisPointerComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'

echarts.use([LineChart, GridComponent, TooltipComponent, LegendComponent, MarkAreaComponent, AxisPointerComponent, CanvasRenderer])

export type EChartsOption = echarts.EChartsCoreOption

/** Thin ECharts wrapper: init once, apply the latest option at most once per animation frame. */
export function EChart({ option, className }: { option: EChartsOption; className?: string }) {
  const el = useRef<HTMLDivElement>(null)
  const chart = useRef<echarts.ECharts | null>(null)
  const pending = useRef<EChartsOption | null>(null)
  const raf = useRef(0)

  useEffect(() => {
    const c = echarts.init(el.current!)
    chart.current = c
    if (pending.current) c.setOption(pending.current)
    const ro = new ResizeObserver(() => c.resize())
    ro.observe(el.current!)
    return () => {
      cancelAnimationFrame(raf.current)
      raf.current = 0 // a cancelled frame must not block future updates (StrictMode remounts)
      ro.disconnect()
      c.dispose()
      chart.current = null
    }
  }, [])

  useEffect(() => {
    pending.current = option
    if (raf.current) return
    raf.current = requestAnimationFrame(() => {
      raf.current = 0
      if (chart.current && pending.current) chart.current.setOption(pending.current, { lazyUpdate: true })
    })
  }, [option])

  return <div ref={el} className={className} />
}
