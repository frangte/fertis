import type {
  Alarm, Circulation, Cluster, Command, CommandResult, Component, Device, DraftPreviewBody, Farm, Items, Job, JobDetail, LiveState, Me, Overview,
  Preview, Product, Recipe, Role, Schedule, TelemetryPoint, User,
} from './types'

/** Error body from docs/api.md: {"error":{"code","message"}} */
export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) { super(message) }
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const raw = body instanceof Blob // files go as-is (firmware upload)
  const res = await fetch('/api/v1' + path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined || raw ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  let json: any
  try { json = text ? JSON.parse(text) : undefined } catch { json = undefined }
  if (!res.ok) {
    const e = json?.error
    const byStatus: Record<number, string> = { 400: 'bad_request', 401: 'unauthorized', 403: 'forbidden', 404: 'not_found', 409: 'conflict', 504: 'timeout' }
    throw new ApiError(res.status, e?.code ?? byStatus[res.status] ?? 'internal', e?.message ?? (text || res.statusText))
  }
  return json as T
}

/** Builds "?a=1&b=2" from defined, non-empty values. */
const qs = (o: Record<string, string | number | undefined | null>) => {
  const p = new URLSearchParams()
  for (const [k, v] of Object.entries(o)) if (v !== undefined && v !== null && v !== '') p.set(k, String(v))
  const s = p.toString()
  return s ? '?' + s : ''
}

export type ProductBody = { code: string; name: string; description: string; fw_version: string; components: Component[] }

export type ConfigPatch = {
  name?: string
  greenhouses?: { no: number; name: string; enabled: boolean }[]
  dosing_pairs?: { no: number; name: string; enabled: boolean }[]
  thresholds?: Record<string, number>
  circulation?: Circulation
}

export const api = {
  login: (username: string, password: string) => req<Me>('POST', '/auth/login', { username, password }),
  logout: () => req<void>('POST', '/auth/logout'),
  me: () => req<Me>('GET', '/me'),

  users: () => req<Items<User>>('GET', '/users'),
  createUser: (u: { username: string; password: string; role: Role; farm_id: number | null }) => req<User>('POST', '/users', u),
  setPassword: (id: number, password: string) => req<void>('PATCH', `/users/${id}`, { password }),
  deleteUser: (id: number) => req<void>('DELETE', `/users/${id}`),

  farms: () => req<Items<Farm>>('GET', '/farms'),
  /** admin: the farm's first admin account, created with it. */
  createFarm: (f: Partial<Farm> & { admin?: { username: string; password: string } }) => req<Farm>('POST', '/farms', f),
  updateFarm: (id: number, f: Partial<Farm>) => req<Farm>('PATCH', `/farms/${id}`, f),
  overview: (farmId: number) => req<Overview>('GET', `/farms/${farmId}/overview`),

  setTelegram: (farmId: number, chat_id: string) => req<Farm>('PATCH', `/farms/${farmId}/telegram`, { chat_id }),
  /** Sends a test message to the farm's chat; 503 when the server has no bot token. */
  testTelegram: (farmId: number) => req<void>('POST', `/farms/${farmId}/telegram/test`),

  products: () => req<Items<Product>>('GET', '/products'),
  createProduct: (p: ProductBody) => req<Product>('POST', '/products', p),
  updateProduct: (id: number, p: Partial<ProductBody>) => req<Product>('PATCH', `/products/${id}`, p),
  deleteProduct: (id: number) => req<void>('DELETE', `/products/${id}`),
  uploadFirmware: (id: number, file: File) =>
    req<{ filename: string; sha256: string; size: number }>('PUT', `/products/${id}/firmware${qs({ filename: file.name })}`, file),
  firmwareUrl: (id: number) => `/api/v1/products/${id}/firmware`,

  devices: () => req<Items<Device>>('GET', '/devices'),
  registerDevice: (d: { id: string; product_id: number; farm_id: number; greenhouses: number; name: string }) => req<Cluster>('POST', '/devices', d),

  cluster: (id: number) => req<{ cluster: Cluster; live: LiveState }>('GET', `/clusters/${id}`),
  telemetry: (id: number, from: Date, to: Date, bucket = 'raw') =>
    req<Items<TelemetryPoint>>('GET', `/clusters/${id}/telemetry${qs({ from: from.toISOString(), to: to.toISOString(), bucket })}`),
  commands: (id: number) => req<Items<Command>>('GET', `/clusters/${id}/commands?limit=50`),
  patchConfig: (id: number, body: ConfigPatch) => req<CommandResult>('PATCH', `/clusters/${id}/config`, body),
  runNow: (id: number, greenhouse_no: number, recipe_id: number) =>
    req<CommandResult>('POST', `/clusters/${id}/run-now`, { greenhouse_no, recipe_id }),
  stop: (id: number) => req<CommandResult>('POST', `/clusters/${id}/stop`),
  resetFault: (id: number) => req<CommandResult>('POST', `/clusters/${id}/reset-fault`),
  ping: (id: number) => req<CommandResult>('POST', `/clusters/${id}/ping`),

  recipes: (farmId: number) => req<Items<Recipe>>('GET', `/recipes${qs({ farm_id: farmId })}`),
  createRecipe: (r: Omit<Recipe, 'id'>) => req<Recipe>('POST', '/recipes', r),
  updateRecipe: (id: number, r: Partial<Recipe>) => req<Recipe>('PATCH', `/recipes/${id}`, r),
  deleteRecipe: (id: number) => req<void>('DELETE', `/recipes/${id}`),

  schedules: (farmId: number) => req<Items<Schedule>>('GET', `/schedules${qs({ farm_id: farmId })}`),
  createSchedule: (s: Omit<Schedule, 'id'>) => req<Schedule>('POST', '/schedules', s),
  updateSchedule: (id: number, s: Partial<Schedule>) => req<Schedule>('PATCH', `/schedules/${id}`, s),
  deleteSchedule: (id: number) => req<void>('DELETE', `/schedules/${id}`),
  preview: (farmId: number) => req<Preview>('GET', `/schedules/preview${qs({ farm_id: farmId })}`),
  /** Plans the unsaved schedule with the farm's others (replace_id: the one being edited is left out). */
  previewDraft: (b: DraftPreviewBody) => req<Preview>('POST', '/schedules/preview', b),

  jobs: (f: { cluster_id?: number; greenhouse_id?: number; state?: string; from?: string; to?: string; limit?: number }) =>
    req<Items<Job>>('GET', `/jobs${qs(f)}`),
  job: (id: string) => req<JobDetail>('GET', `/jobs/${encodeURIComponent(id)}`),

  alarms: (f: { state?: 'open' | 'closed'; severity?: string; cluster_id?: number }) => req<Items<Alarm>>('GET', `/alarms${qs(f)}`),
  ackAlarm: (id: number, note: string) => req<Alarm>('POST', `/alarms/${id}/ack`, { note }),
}
