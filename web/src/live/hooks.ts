import { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'
import type { LiveState } from '../api/types'
import { useLive } from './store'
import { WINDOW_MS, type Point } from './merge'

const EMPTY: Point[] = []

/** 15-minute series for a cluster: seeded once from REST, then kept live by the WS store. */
export function useClusterSeries(clusterId: number): Point[] {
  const seed = useLive((s) => s.seedSeries)
  const q = useQuery({
    queryKey: ['telemetry', clusterId],
    queryFn: () => {
      const to = new Date()
      return api.telemetry(clusterId, new Date(to.getTime() - WINDOW_MS), to)
    },
    staleTime: Infinity,
    refetchOnWindowFocus: false,
  })
  useEffect(() => { if (q.data) seed(clusterId, q.data.items) }, [q.data, clusterId, seed])
  return useLive((s) => s.series[clusterId]) ?? EMPTY
}

/** Put a REST LiveState into the store unless the store already holds newer telemetry from WS. */
export function useSeedLive(clusterId: number, rest: LiveState | undefined) {
  const setLive = useLive((s) => s.setLive)
  useEffect(() => {
    if (!rest) return
    const cur = useLive.getState().live[clusterId]
    const curSeq = cur?.telemetry?.seq ?? -1
    const restSeq = rest.telemetry?.seq ?? -1
    setLive(clusterId, curSeq > restSeq ? { ...rest, telemetry: cur!.telemetry, mode: cur!.mode, state: cur!.state } : rest)
  }, [clusterId, rest, setLive])
}

/** Active greenhouse number from B8 R1..R5, or null. */
export function activeZone(b8?: string): number | null {
  if (!b8) return null
  const i = b8.slice(0, 5).indexOf('1')
  return i < 0 ? null : i + 1
}
