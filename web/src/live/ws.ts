import { useEffect } from 'react'
import type { QueryClient } from '@tanstack/react-query'
import type { WsMsg } from '../api/types'
import { useLive } from './store'

type Sub = { farm_id: number } | { cluster_id: number }

// Single shared socket. Subscriptions are ref-counted so pages can mount/unmount freely.
const subs = new Map<string, number>()
let ws: WebSocket | null = null
let stopped = true
let retry = 0
let timer: ReturnType<typeof setTimeout> | undefined
let opened = false
let qc: QueryClient | null = null

function send(o: object) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(o))
}

function connect() {
  const { setWsStatus, ingest } = useLive.getState()
  setWsStatus('connecting')
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  const sock = new WebSocket(`${proto}://${location.host}/api/v1/ws`)
  ws = sock
  sock.onopen = () => {
    retry = 0
    setWsStatus('open')
    for (const key of subs.keys()) send({ op: 'subscribe', ...JSON.parse(key) })
    // After a reconnect, refill whatever we missed while the socket was down.
    if (opened) qc?.invalidateQueries({ queryKey: ['telemetry'] })
    opened = true
  }
  sock.onmessage = (ev) => {
    let m: WsMsg
    try { m = JSON.parse(ev.data) } catch { return }
    ingest(m)
    // History views refetch on the (rare) state-changing messages; telemetry never triggers a refetch.
    const stale: Record<string, string[][]> = {
      alarm: [['overview'], ['alarms']],
      job_update: [['overview'], ['jobs'], ['job'], ['preview']],
      cmd_ack: [['commands']],
    }
    for (const queryKey of stale[m.type] ?? []) qc?.invalidateQueries({ queryKey })
  }
  sock.onclose = () => {
    if (ws !== sock) return // a replaced socket (e.g. StrictMode remount) must not reconnect
    ws = null
    setWsStatus('closed')
    if (stopped) return
    const delay = Math.min(10_000, 500 * 2 ** retry++) + Math.random() * 300
    timer = setTimeout(connect, delay)
  }
}

/** Opens the shared socket while mounted (place once, inside the authenticated layout). */
export function useLiveConnection(queryClient: QueryClient) {
  useEffect(() => {
    qc = queryClient
    stopped = false
    connect()
    return () => {
      stopped = true
      clearTimeout(timer)
      ws?.close()
      ws = null
      opened = false
      useLive.getState().setWsStatus('closed')
    }
  }, [queryClient])
}

/** Subscribes to live messages for a farm or a cluster while mounted. */
export function useSubscription(sub: Sub | null) {
  const key = sub ? JSON.stringify(sub) : null
  useEffect(() => {
    if (!key) return
    const n = subs.get(key) ?? 0
    subs.set(key, n + 1)
    if (n === 0) send({ op: 'subscribe', ...JSON.parse(key) })
    return () => {
      const left = (subs.get(key) ?? 1) - 1
      if (left > 0) { subs.set(key, left); return }
      subs.delete(key)
      send({ op: 'unsubscribe', ...JSON.parse(key) })
    }
  }, [key])
}
