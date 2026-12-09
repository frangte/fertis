import { create } from 'zustand'
import type { Alarm, Device, LiveState, Telemetry, TelemetryPoint, WsMsg } from '../api/types'
import { mergePoints, toPoint, type Point } from './merge'

/** End-to-end latency of the last telemetry message for a cluster (ms). */
export interface Latency { e2e: number; deviceToServer: number; serverToBrowser: number }

export type WsStatus = 'connecting' | 'open' | 'closed'

interface LiveStore {
  wsStatus: WsStatus
  live: Record<number, LiveState>
  series: Record<number, Point[]>
  latency: Record<number, Latency>
  pending: Record<string, Device>
  /** Unacknowledged alarms (any severity), kept live from WS; drives the toast/sound notifier. */
  openAlarms: Record<number, Alarm>
  farmId: number | null

  setWsStatus: (s: WsStatus) => void
  setFarmId: (id: number | null) => void
  setLive: (clusterId: number, s: LiveState) => void
  seedSeries: (clusterId: number, pts: TelemetryPoint[]) => void
  setPending: (devs: Device[]) => void
  removePending: (id: string) => void
  setOpenAlarms: (a: Alarm[]) => void
  ingest: (m: WsMsg) => void
}

const savedFarm = Number(localStorage.getItem('ferti.farmId')) || null

export const useLive = create<LiveStore>((set) => ({
  wsStatus: 'closed',
  live: {},
  series: {},
  latency: {},
  pending: {},
  openAlarms: {},
  farmId: savedFarm,

  setWsStatus: (wsStatus) => set({ wsStatus }),
  setFarmId: (farmId) => {
    if (farmId) localStorage.setItem('ferti.farmId', String(farmId))
    else localStorage.removeItem('ferti.farmId')
    set({ farmId })
  },
  setLive: (id, s) => set((st) => ({ live: { ...st.live, [id]: s } })),
  seedSeries: (id, pts) =>
    set((st) => ({ series: { ...st.series, [id]: mergePoints(st.series[id] ?? [], pts.map(toPoint), Date.now()) } })),
  setPending: (devs) => set({ pending: Object.fromEntries(devs.map((d) => [d.id, d])) }),
  removePending: (id) => set((st) => {
    const { [id]: _, ...rest } = st.pending
    return { pending: rest }
  }),

  setOpenAlarms: (list) => set({ openAlarms: Object.fromEntries(list.filter((a) => !a.acked_at).map((a) => [a.id, a])) }),

  ingest: (m) => set((st) => {
    const cid = m.cluster_id
    switch (m.type) {
      case 'telemetry': {
        if (cid == null) return {}
        const t = m.data as Telemetry
        const now = Date.now()
        const devTs = m.device_ts ? Date.parse(m.device_ts) : Date.parse(t.ts)
        const recv = Date.parse(m.received_at)
        const prev = st.live[cid]
        const patch: Partial<LiveStore> = {
          series: { ...st.series, [cid]: mergePoints(st.series[cid] ?? [], [toPoint(t)], now) },
        }
        // Replayed telemetry is old: it fills the chart but must not overwrite live readings/latency.
        if (!t.replayed && (!prev?.telemetry || t.seq > prev.telemetry.seq)) {
          if (prev) {
            patch.live = {
              ...st.live,
              [cid]: { ...prev, online: true, telemetry: t, mode: t.mode, state: t.state, job_id: t.job_id ?? '',
                received_at: m.received_at, latency_ms: recv - devTs },
            }
          }
          patch.latency = {
            ...st.latency,
            [cid]: { e2e: now - devTs, deviceToServer: recv - devTs, serverToBrowser: now - recv },
          }
        }
        return patch
      }
      case 'cluster_state':
        return cid == null ? {} : { live: { ...st.live, [cid]: m.data as LiveState } }
      case 'device_pending': {
        const d = m.data as Device
        if (d.claim_state === 'pending') return { pending: { ...st.pending, [d.id]: d } }
        const { [d.id]: _, ...rest } = st.pending
        return { pending: rest }
      }
      case 'alarm': {
        const a = m.data as Alarm
        if (!a.acked_at) return { openAlarms: { ...st.openAlarms, [a.id]: a } }
        const { [a.id]: _, ...rest } = st.openAlarms
        return { openAlarms: rest }
      }
      default:
        return {}
    }
  }),
}))
