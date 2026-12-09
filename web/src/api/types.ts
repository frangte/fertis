// Mirrors docs/api.md and pkg/protocol. Keep field names identical to the JSON.

export type Severity = 'critical' | 'high' | 'medium' | 'low'
export type JobState = 'planned' | 'synced' | 'running' | 'done' | 'failed' | 'missed' | 'interrupted' | 'cancelled'

export interface Farm { id: number; name: string; address: string; max_concurrent_pumps: number; timezone: string }

export interface Device {
  id: string; claim_state: 'pending' | 'assigned'; model: string; fw_version: string; greenhouses: number
  first_seen: string; last_seen: string | null; online: boolean
}

export interface Greenhouse { id: number; cluster_id: number; no: number; name: string; enabled: boolean }

export interface Thresholds {
  p_trip_bar: number; t_trip_ms: number; p_min_bar: number; t_rise_s: number; t_low_s: number; t_valve_s: number
  t_relief_s: number; t_ec_s: number; t_ec_rise_s: number; [extra: string]: number
}

export interface DeviceConfig {
  config_version: number
  greenhouses: { no: number; name: string; enabled: boolean }[]
  dosing_pairs: { no: number; name: string; enabled: boolean }[]
  floats?: Record<string, number>
  thresholds: Thresholds
  telemetry: { running_ms: number; idle_ms: number }
}

export interface Cluster {
  id: number; farm_id: number; device_id: string; name: string; config_version: number
  schedule_version: number; config: DeviceConfig; greenhouses: Greenhouse[]
}

/** protocol.Telemetry as sent by the device. Readings are null when the sensor is faulted. */
export interface Telemetry {
  seq: number; ts: string; mode: string; state: string; job_id?: string
  pressure_bar: number | null; pressure2_bar: number | null; ec: number | null; ph: number | null; water_temp_c: number | null
  b8_relays: string; e8_relays: string; di: string; ai_ma: number[]; rs485: { e8: boolean; probe: boolean }
  replayed?: boolean
}

export interface Fault { code: string; message?: string; since: string }

export interface LiveState {
  device_id: string; cluster_id: number | null; online: boolean; claim_state: string
  mode: string; state: string; job_id: string; fault: Fault | null
  config_version: number; schedule_version: number; buffer_len: number; fw_version: string
  telemetry: Telemetry | null
  last_seen: string | null; received_at: string | null; latency_ms: number | null
}

export interface TelemetryPoint {
  ts: string; pressure_bar: number | null; pressure2_bar: number | null; ec: number | null; ph: number | null
  water_temp_c: number | null; replayed: boolean; state?: string; b8_relays?: string; e8_relays?: string
  seq?: number // present on points that came from WS
}

export interface Alarm {
  id: number; cluster_id: number | null; device_id: string; job_id: string | null; code: string; severity: Severity
  source: 'device' | 'server'; latched: boolean; message: string; raised_at: string; cleared_at: string | null
  acked_at: string | null; ack_note: string
}

export interface Job {
  id: string; schedule_id: number | null; cluster_id: number; greenhouse_id: number; greenhouse_no: number
  recipe_id: number; start_at: string; planned_start_at: string; shifted: boolean; state: JobState; step: string
  started_at: string | null; ended_at: string | null; fault_code: string; source: 'manual' | 'schedule'
}

export interface Command {
  cmd_id: string; device_id: string; type: string; payload: unknown; sent_at: string; ack_at: string | null
  ok: boolean | null; reason: string; rtt_ms: number | null
}

export interface CommandResult {
  command: Command; ack: { ok: boolean; reason?: string; rtt_ms: number } | null; job_id?: string
}

export interface OverviewCluster { cluster: Cluster; live: LiveState; open_alarms: number; active_greenhouse_no: number | null }
export interface Overview { farm: Farm; clusters: OverviewCluster[] }

export type WsType = 'cluster_state' | 'telemetry' | 'job_update' | 'alarm' | 'device_pending' | 'cmd_ack'
export interface WsMsg<T = unknown> {
  type: WsType; farm_id: number | null; cluster_id: number | null; device_id: string
  device_ts: string | null; received_at: string; pushed_at: string; data: T
}

export interface Items<T> { items: T[] }
