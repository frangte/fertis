import type {
  Cluster, CommandResult, Device, Farm, Items, LiveState, Overview, TelemetryPoint,
} from './types'

/** Error body from docs/api.md: {"error":{"code","message"}} */
export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) { super(message) }
}

async function req<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch('/api/v1' + path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (res.status === 204) return undefined as T
  const text = await res.text()
  const json = text ? JSON.parse(text) : undefined
  if (!res.ok) {
    const e = json?.error
    throw new ApiError(res.status, e?.code ?? 'internal', e?.message ?? res.statusText)
  }
  return json as T
}

export const api = {
  login: (username: string, password: string) => req<{ username: string }>('POST', '/auth/login', { username, password }),
  logout: () => req<void>('POST', '/auth/logout'),
  me: () => req<{ username: string }>('GET', '/me'),

  farms: () => req<Items<Farm>>('GET', '/farms'),
  createFarm: (f: Partial<Farm>) => req<Farm>('POST', '/farms', f),
  updateFarm: (id: number, f: Partial<Farm>) => req<Farm>('PATCH', `/farms/${id}`, f),
  overview: (farmId: number) => req<Overview>('GET', `/farms/${farmId}/overview`),

  pendingDevices: () => req<Items<Device>>('GET', '/devices?claim_state=pending'),
  assign: (id: string, body: { farm_id: number; cluster_name: string; greenhouse_names: string[] }) =>
    req<Cluster>('POST', `/devices/${encodeURIComponent(id)}/assign`, body),

  cluster: (id: number) => req<{ cluster: Cluster; live: LiveState }>('GET', `/clusters/${id}`),
  telemetry: (id: number, from: Date, to: Date, bucket = 'raw') =>
    req<Items<TelemetryPoint>>('GET',
      `/clusters/${id}/telemetry?from=${encodeURIComponent(from.toISOString())}&to=${encodeURIComponent(to.toISOString())}&bucket=${bucket}`),
  ping: (id: number) => req<CommandResult>('POST', `/clusters/${id}/ping`),
}
