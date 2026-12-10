// Dev-only fake backend (VITE_MOCK=1 npm run dev). Patches fetch + WebSocket so the UI
// runs without the Go server. Not bundled in production builds.
// shortcut: covers only the Wave 1 endpoints; delete once the real backend is always available.
import type { Cluster, Device, Farm, LiveState, Telemetry, WsMsg } from './api/types'

const farms: Farm[] = [{ id: 1, name: 'Trại mẫu Đà Lạt', address: '', max_concurrent_pumps: 2, timezone: 'Asia/Ho_Chi_Minh' }]
const pending: Device[] = [
  { id: 'sim-003', claim_state: 'pending', model: 'B8+E8v3-sim', fw_version: '0.1.0', greenhouses: 5, first_seen: new Date().toISOString(), last_seen: null, online: true },
]
const mkCluster = (id: number, dev: string, n = 5): Cluster => ({
  id, farm_id: 1, device_id: dev, name: `Cụm ${id}`, config_version: 1, schedule_version: 1,
  config: { config_version: 1, greenhouses: [], dosing_pairs: [{ no: 3, name: 'Rau lá', enabled: true }], thresholds: {} as never, telemetry: { running_ms: 2000, idle_ms: 60000 } },
  greenhouses: Array.from({ length: n }, (_, i) => ({ id: id * 10 + i, cluster_id: id, no: i + 1, name: `Nhà ${String.fromCharCode(64 + id)}${i + 1}`, enabled: true })),
})
const clusters: Cluster[] = [mkCluster(1, 'sim-001'), mkCluster(2, 'sim-002')]
let seq = 1000
const tel = (c: Cluster, ts = Date.now()): Telemetry => {
  const dosing = c.id === 1
  return {
    seq: seq++, ts: new Date(ts).toISOString(), mode: 'auto', state: dosing ? 'DOSING' : 'IDLE', job_id: dosing ? 'j-mock' : undefined,
    pressure_bar: dosing ? 2.5 + Math.sin(ts / 9000) * 0.2 : 0, pressure2_bar: dosing ? 2.3 : 0,
    ec: dosing ? 1.6 + Math.sin(ts / 30000) * 0.3 : 0.3, ph: dosing ? 6.2 : 7.0, water_temp_c: 27.1,
    b8_relays: dosing ? '01000100' : '00000000', e8_relays: dosing ? '00100000' : '00000000', di: '10010000',
    ai_ma: [0, 0, dosing ? 8 : 4, dosing ? 7.7 : 4], rs485: { e8: true, probe: true },
  }
}
const live = (c: Cluster): LiveState => ({
  device_id: c.device_id, cluster_id: c.id, online: true, claim_state: 'assigned', mode: 'auto', state: 'IDLE', job_id: '',
  fault: null, config_version: 1, schedule_version: 1, buffer_len: 0, fw_version: '0.1.0', telemetry: tel(c),
  last_seen: new Date().toISOString(), received_at: new Date().toISOString(), latency_ms: 40,
})

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
let authed = false

const realFetch = window.fetch.bind(window)
window.fetch = async (input, init) => {
  const url = new URL(typeof input === 'string' ? input : (input as Request).url, location.origin)
  if (!url.pathname.startsWith('/api/v1')) return realFetch(input, init)
  const p = url.pathname.slice(7), m = init?.method ?? 'GET'
  const body = init?.body ? JSON.parse(init.body as string) : {}
  await new Promise((r) => setTimeout(r, 80))
  if (p === '/auth/login') return body.password === 'admin123' ? ((authed = true), json({ username: body.username })) : json({ error: { code: 'unauthorized', message: 'bad credentials' } }, 401)
  if (p === '/auth/logout') { authed = false; return new Response(null, { status: 204 }) }
  if (!authed) return json({ error: { code: 'unauthorized', message: 'login required' } }, 401)
  if (p === '/me') return json({ id: 1, username: 'admin', role: 'superadmin', tenant: null })
  if (p === '/farms' && m === 'GET') return json({ items: farms })
  if (p === '/farms' && m === 'POST') { const f = { id: farms.length + 1, address: '', timezone: 'Asia/Ho_Chi_Minh', max_concurrent_pumps: 2, ...body }; farms.push(f); return json(f) }
  let r = p.match(/^\/farms\/(\d+)$/)
  if (r && m === 'PATCH') { const f = farms.find((x) => x.id === +r![1])!; Object.assign(f, body); return json(f) }
  r = p.match(/^\/farms\/(\d+)\/overview$/)
  if (r) return json({ farm: farms.find((x) => x.id === +r![1]), clusters: clusters.filter((c) => c.farm_id === +r![1]).map((c) => ({ cluster: c, live: live(c), open_alarms: c.id === 2 ? 1 : 0, active_greenhouse_no: null })) })
  if (p === '/devices') return json({ items: pending })
  r = p.match(/^\/devices\/([^/]+)\/assign$/)
  if (r) {
    const d = pending.splice(pending.findIndex((x) => x.id === r![1]), 1)[0]
    const c = mkCluster(clusters.length + 1, d.id, body.greenhouse_names.length)
    c.name = body.cluster_name; c.farm_id = body.farm_id
    c.greenhouses.forEach((g, i) => (g.name = body.greenhouse_names[i]))
    clusters.push(c)
    return json(c)
  }
  r = p.match(/^\/clusters\/(\d+)$/)
  if (r) { const c = clusters.find((x) => x.id === +r![1]); return c ? json({ cluster: c, live: live(c) }) : json({ error: { code: 'not_found', message: 'no cluster' } }, 404) }
  r = p.match(/^\/clusters\/(\d+)\/telemetry$/)
  if (r) {
    const c = clusters.find((x) => x.id === +r![1])!
    const from = Date.parse(url.searchParams.get('from')!), to = Date.parse(url.searchParams.get('to')!)
    const items = []
    for (let t = from; t < to; t += 5000) items.push({ ...tel(c, t), replayed: false })
    return json({ items })
  }
  r = p.match(/^\/clusters\/(\d+)\/ping$/)
  if (r) return json({ command: { cmd_id: 'c-mock' }, ack: { ok: true, rtt_ms: 30 + Math.round(Math.random() * 20) } })
  return json({ error: { code: 'not_found', message: p } }, 404)
}

class MockSocket extends EventTarget {
  readyState = 0
  onopen: ((e: Event) => void) | null = null
  onmessage: ((e: MessageEvent) => void) | null = null
  onclose: ((e: CloseEvent) => void) | null = null
  private timer: ReturnType<typeof setInterval> | undefined
  constructor(_url: string) {
    super()
    setTimeout(() => {
      this.readyState = 1
      this.onopen?.(new Event('open'))
      this.timer = setInterval(() => {
        for (const c of clusters) {
          const t = tel(c), now = new Date().toISOString()
          const m: WsMsg = { type: 'telemetry', farm_id: c.farm_id, cluster_id: c.id, device_id: c.device_id, device_ts: t.ts, received_at: now, pushed_at: now, data: t }
          this.onmessage?.(new MessageEvent('message', { data: JSON.stringify(m) }))
        }
      }, 1000)
      if (pending.length < 2) setTimeout(() => {
        const d: Device = { id: 'sim-004', claim_state: 'pending', model: 'B8+E8v3-sim', fw_version: '0.1.0', greenhouses: 3, first_seen: new Date().toISOString(), last_seen: null, online: true }
        pending.push(d)
        const now = new Date().toISOString()
        this.onmessage?.(new MessageEvent('message', { data: JSON.stringify({ type: 'device_pending', farm_id: null, cluster_id: null, device_id: d.id, device_ts: null, received_at: now, pushed_at: now, data: d }) }))
      }, 3000)
    }, 50)
  }
  send(_d: string) {}
  close() { clearInterval(this.timer); this.readyState = 3; this.onclose?.(new CloseEvent('close')) }
}
Object.assign(MockSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 })
window.WebSocket = MockSocket as unknown as typeof WebSocket
