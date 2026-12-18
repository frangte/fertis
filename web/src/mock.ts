// Dev-only fake backend (VITE_MOCK=1 npm run dev). Patches fetch + WebSocket so the UI
// runs without the Go server. Not bundled in production builds.
// shortcut: covers only the Wave 1 endpoints; delete once the real backend is always available.
import type { Cluster, Farm, LiveState, PreviewJob, Recipe, Schedule, Telemetry, WsMsg } from './api/types'

const ME = { id: 1, username: 'admin', role: 'superadmin', farm: null, telegram_bot: 'fertis_smart_farm_bot', telegram_linked: false } // login returns Me, like the server
const farms: Farm[] = [{ id: 1, name: 'Trại mẫu Đà Lạt', address: '', timezone: 'Asia/Ho_Chi_Minh' }]
const mkCluster = (id: number, dev: string, n = 5): Cluster => ({
  id, farm_id: 1, device_id: dev, name: `Cụm ${id}`, config_version: 1, schedule_version: 1,
  config: { config_version: 1, greenhouses: [], dosing_pairs: [{ no: 3, name: 'Rau lá', enabled: true }], thresholds: {} as never, telemetry: { running_ms: 2000, idle_ms: 60000 } },
  greenhouses: Array.from({ length: n }, (_, i) => ({ id: id * 10 + i, cluster_id: id, no: i + 1, name: `Nhà ${String.fromCharCode(64 + id)}${i + 1}`, enabled: true })),
})
const clusters: Cluster[] = [mkCluster(1, 'sim-001'), mkCluster(2, 'sim-002')]
const recipes: Recipe[] = [{ id: 1, farm_id: 1, name: 'Rau lá', dosing_pair: 3, pre_s: 60, dose_s: 300, flush_s: 120, ec_min: null, ec_max: null, ph_min: null, ph_max: null, stop_on_ec: false }]
const schedules: Schedule[] = [{ id: 1, cluster_id: 1, greenhouse_id: null, recipe_id: 1, start_time: '06:00', end_time: '16:00', runs: 5, days_of_week: [1, 2, 3, 4, 5, 6, 7], valid_from: null, valid_to: null, enabled: true }]
const RUN_MS = 8 * 60_000 // mock run length; greenhouses of an "all" schedule go back to back
/** Draft occurrences like the real planner: runs spread start..end, one greenhouse after another. */
const draftJobs = (s: Omit<Schedule, 'id'>, from: number, to: number): PreviewJob[] => {
  const ghs = clusters.find((c) => c.id === s.cluster_id)?.greenhouses.filter((g) => (s.greenhouse_id == null ? g.enabled : g.id === s.greenhouse_id)) ?? []
  const [sh, sm] = s.start_time.split(':').map(Number), [eh, em] = (s.end_time ?? s.start_time).split(':').map(Number)
  const step = s.runs > 1 ? ((eh * 60 + em) - (sh * 60 + sm)) / (s.runs - 1) : 0
  const out: PreviewJob[] = []
  const day = new Date(from); day.setHours(0, 0, 0, 0)
  for (; day.getTime() < to; day.setDate(day.getDate() + 1)) {
    const ymd = `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, '0')}-${String(day.getDate()).padStart(2, '0')}`
    if (!s.days_of_week.includes((day.getDay() + 6) % 7 + 1) || (s.valid_from && ymd < s.valid_from) || (s.valid_to && ymd > s.valid_to)) continue
    for (let r = 0; r < s.runs; r++) {
      const base = new Date(day.getFullYear(), day.getMonth(), day.getDate(), 0, Math.round(sh * 60 + sm + r * step)).getTime()
      ghs.forEach((g, i) => {
        const start = base + i * RUN_MS
        if (start < from || start >= to) return
        out.push({ id: `d-${ymd}-${r}-${g.no}`, schedule_id: null, cluster_id: s.cluster_id, greenhouse_id: g.id, greenhouse_no: g.no, recipe_id: s.recipe_id,
          start_at: new Date(start).toISOString(), end_at: new Date(start + RUN_MS).toISOString(), planned_start_at: new Date(base).toISOString(),
          shifted: i > 0, state: 'planned', step: '', started_at: null, ended_at: null, fault_code: '', source: 'schedule', draft: true })
      })
    }
  }
  return out
}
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
  if (p === '/auth/login') return body.password === 'admin123' ? ((authed = true), json(ME)) : json({ error: { code: 'unauthorized', message: 'bad credentials' } }, 401)
  if (p === '/auth/logout') { authed = false; return new Response(null, { status: 204 }) }
  if (!authed) return json({ error: { code: 'unauthorized', message: 'login required' } }, 401)
  if (p === '/me') return json(ME)
  if (p === '/me/telegram/link') return json({ url: 'https://t.me/fertis_smart_farm_bot?start=mock' })
  let r: RegExpMatchArray | null
  if (p === '/farms' && m === 'GET') return json({ items: farms })
  if (p === '/farms' && m === 'POST') { const f = { id: farms.length + 1, address: '', timezone: 'Asia/Ho_Chi_Minh', ...body }; farms.push(f); return json(f) }
  r = p.match(/^\/farms\/(\d+)$/)
  if (r && m === 'PATCH') { const f = farms.find((x) => x.id === +r![1])!; Object.assign(f, body); return json(f) }
  r = p.match(/^\/farms\/(\d+)\/overview$/)
  if (r) return json({ farm: farms.find((x) => x.id === +r![1]), clusters: clusters.filter((c) => c.farm_id === +r![1]).map((c) => ({ cluster: c, live: live(c), open_alarms: c.id === 2 ? 1 : 0, active_greenhouse_no: null })) })
  if (p === '/recipes') return json({ items: recipes })
  if (p === '/schedules' && m === 'GET') return json({ items: schedules })
  if (p === '/schedules' && m === 'POST') { const x = { id: schedules.length + 1, ...body }; schedules.push(x); return json(x) }
  if (p === '/schedules/preview' && m === 'GET') {
    const from = Date.parse(url.searchParams.get('from') ?? '') || Date.now(), to = Date.parse(url.searchParams.get('to') ?? '') || from + 48 * 3600_000
    const items = schedules.filter((s) => s.enabled).flatMap((s) => draftJobs(s, from, to).map((j): PreviewJob => ({
      ...j, id: `${s.id}-${j.id}`, schedule_id: s.id, draft: false, state: Date.parse(j.end_at) < Date.now() ? (j.greenhouse_no === 3 ? 'missed' : 'done') : 'planned' })))
    return json({ items, warnings: [] })
  }
  if (p === '/schedules/preview' && m === 'POST') return json({ items: draftJobs(body.schedule, Date.parse(body.from), Date.parse(body.to)), warnings: [] })
  r = p.match(/^\/schedules\/(\d+)$/)
  if (r && m === 'PATCH') { const x = schedules.find((y) => y.id === +r![1])!; Object.assign(x, body); return json(x) }
  if (r && m === 'DELETE') { schedules.splice(schedules.findIndex((y) => y.id === +r![1]), 1); return new Response(null, { status: 204 }) }
  if (p === '/products') return json({ items: [] })
  if (p === '/devices' && m === 'GET') return json({ items: [] })
  if (p === '/devices' && m === 'POST') {
    const c = mkCluster(clusters.length + 1, body.id, body.greenhouses)
    c.name = body.id; c.farm_id = body.farm_id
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
    }, 50)
  }
  send(_d: string) {}
  close() { clearInterval(this.timer); this.readyState = 3; this.onclose?.(new CloseEvent('close')) }
}
Object.assign(MockSocket, { CONNECTING: 0, OPEN: 1, CLOSING: 2, CLOSED: 3 })
window.WebSocket = MockSocket as unknown as typeof WebSocket
