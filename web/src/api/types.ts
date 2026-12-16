// Mirrors docs/api.md and pkg/protocol. Keep field names identical to the JSON.

export type Severity = 'critical' | 'high' | 'medium' | 'low'
export type JobState = 'planned' | 'synced' | 'running' | 'done' | 'failed' | 'missed' | 'interrupted' | 'cancelled'

/** A farm (trang trại) is the customer: its users see only it. */
export interface Farm {
  id: number; name: string; address: string; timezone: string
  /** Where the shared Ferti Telegram bot sends this farm's alarms; '' = off. */
  telegram_chat_id: string
}

export type Role = 'superadmin' | 'admin' | 'member'
export interface Me { id: number; username: string; role: Role; farm: { id: number; name: string } | null }
export interface User { id: number; username: string; role: Role; farm_id: number | null; created_at: string }

export interface Component { name: string; qty: number }
export interface Product {
  id: number; code: string; name: string; description: string; fw_version: string; components: Component[]; created_at: string
  firmware_filename: string | null; firmware_sha256: string | null; firmware_size: number | null; firmware_uploaded_at: string | null
}

/** GET /devices: a registered device with its product and the farm/cluster it went into. */
export interface Device {
  id: string; claim_state: 'pending' | 'assigned'; model: string; fw_version: string; greenhouses: number
  first_seen: string; last_seen: string | null; online: boolean
  product_id: number | null; product_name: string | null
  cluster_id: number | null; cluster_name: string | null; farm_id: number | null; farm_name: string | null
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
  circulation?: Circulation
}

/** Device-side cycle: the recipe runs on each enabled greenhouse in turn, each then rests rest_s. from_min == to_min = all day. */
export interface Circulation {
  enabled: boolean; recipe_id?: number; rest_s: number; from_min: number; to_min: number
  /** Per-greenhouse override: off skips it, otherwise its rest_s and window replace the cluster's. */
  greenhouses?: CircGreenhouse[]
}
export interface CircGreenhouse { no: number; off?: boolean; rest_s: number; from_min: number; to_min: number }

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
  seq: number | null // null for bucketed points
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

export type WsType = 'cluster_state' | 'telemetry' | 'job_update' | 'alarm' | 'cmd_ack'
export interface WsMsg<T = unknown> {
  type: WsType; farm_id: number | null; cluster_id: number | null; device_id: string
  device_ts: string | null; received_at: string; pushed_at: string; data: T
}

export interface Recipe {
  id: number; farm_id: number; name: string; dosing_pair: number; pre_s: number; dose_s: number; flush_s: number
  ec_min: number | null; ec_max: number | null; ph_min: number | null; ph_max: number | null; stop_on_ec: boolean
}

export interface Schedule {
  id: number; cluster_id: number
  greenhouse_id: number | null // null = every enabled greenhouse of the cluster (they run back to back)
  recipe_id: number
  start_time: string // "HH:MM"
  end_time: string | null // "HH:MM": start of the last run; null when runs == 1
  runs: number // 1..24 starts a day, spread evenly from start_time to end_time, both included
  days_of_week: number[] // ISO 1=Mon..7=Sun
  valid_from: string | null; valid_to: string | null; enabled: boolean
}

/** end_at = start_at + estimated duration. draft: an occurrence of the unsaved schedule (POST /schedules/preview). */
export type PreviewJob = Job & { conflict?: string; end_at: string; draft?: boolean }
export interface DraftPreviewBody { schedule: Omit<Schedule, 'id'>; replace_id?: number; from: string; to: string }
export interface PreviewWarning { job_id: string; kind: 'overlap'; message: string }
export interface Preview { items: PreviewJob[]; warnings: PreviewWarning[] }

export interface DeviceEvent { seq: number; ts: string; type: string; job_id?: string; replayed?: boolean; data?: Record<string, unknown> }
export interface JobDetail { job: Job; steps: { step: string; ts: string }[]; events: DeviceEvent[]; telemetry: TelemetryPoint[] }

export interface Items<T> { items: T[] }
