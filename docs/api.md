# Backend REST + WebSocket contract (`/api/v1`)

Shared by `internal/server/api` (agent B) and `web/` (agent C). Types use TypeScript notation; the Go structs mirror them with the same JSON names.
Times are RFC3339 strings, ids of farms/clusters/... are numbers, device and job ids are strings.

## Conventions

- Auth: a session cookie `ferti_session` (HttpOnly, SameSite=Lax, HMAC-signed, 7 days) set by `POST /auth/login`. Users live in the `users` table (bcrypt); the first superadmin is created with `make superadmin` (`server setuser`). Everything except `/auth/login`, `/devices/hello`, `/healthz` and `/internal/*` requires auth (`401`).
- Tenancy: a tenant (nhà vườn) owns farms (`farms.tenant_id`). Roles:
  - `superadmin` — no tenant, sees and does everything: tenants, farms (create, edit, hand to a tenant), device claiming.
  - `admin` — its tenant's farms: everything on clusters (config, run-now, stop, reset-fault, ping), recipes, schedules; manages admin/member accounts of its own tenant.
  - `member` — its tenant's farms: read only, plus `POST /alarms/{id}/ack`.
  A route outside the role is `403 forbidden`; an id from another tenant is `404 not_found` (existence does not leak). List endpoints only return the tenant's rows.
- Errors: HTTP 4xx/5xx with body `{"error":{"code":"not_found","message":"..."}}`. Codes: `bad_request, unauthorized, not_found, conflict, device_offline, timeout, internal`.
- Lists return `{"items":[...]}`.
- Commands (run-now, stop, reset-fault, ping, PATCH config) publish MQTT and **wait up to 5 s for the ack**, then return `CommandResult`. A missing ack returns `ack: null` (not an error); the 30 s no-ack alarm is raised separately.
- Dev: Vite proxies `/api` (including the WS upgrade) to `VITE_API_PROXY` (default `http://localhost:8080`), so the cookie is same-origin.

## Types

```ts
type Farm = { id: number; name: string; address: string; max_concurrent_pumps: number; timezone: string }
type Device = { id: string; claim_state: "pending"|"assigned"; model: string; fw_version: string; greenhouses: number;
                first_seen: string; last_seen: string|null; online: boolean }
type Greenhouse = { id: number; cluster_id: number; no: number; name: string; enabled: boolean }
type Cluster = { id: number; farm_id: number; device_id: string; name: string; config_version: number;
                 schedule_version: number; config: DeviceConfig; greenhouses: Greenhouse[] }
type DeviceConfig = /* protocol.DeviceConfig: config_version, greenhouses[], dosing_pairs[], floats, thresholds, telemetry */
type Recipe = { id: number; farm_id: number; name: string; dosing_pair: number; pre_s: number; dose_s: number; flush_s: number;
                ec_min: number|null; ec_max: number|null; ph_min: number|null; ph_max: number|null; stop_on_ec: boolean }
type Schedule = { id: number; cluster_id: number; greenhouse_id: number; recipe_id: number; start_time: "HH:MM";
                  days_of_week: number[] /* ISO 1=Mon..7=Sun */; valid_from: "YYYY-MM-DD"|null; valid_to: "YYYY-MM-DD"|null; enabled: boolean }
type JobState = "planned"|"synced"|"running"|"done"|"failed"|"missed"|"interrupted"|"cancelled"
type Job = { id: string; schedule_id: number|null; cluster_id: number; greenhouse_id: number; greenhouse_no: number;
             recipe_id: number; start_at: string; planned_start_at: string; shifted: boolean /* start_at != planned_start_at */;
             state: JobState; step: string; started_at: string|null; ended_at: string|null; fault_code: string; source: "manual"|"schedule" }
type Severity = "critical"|"high"|"medium"|"low"
type Alarm = { id: number; cluster_id: number|null; device_id: string; job_id: string|null; code: string; severity: Severity;
               source: "device"|"server"; latched: boolean; message: string; raised_at: string; cleared_at: string|null;
               acked_at: string|null; ack_note: string }
type Command = { cmd_id: string; device_id: string; type: string; payload: object; sent_at: string; ack_at: string|null;
                 ok: boolean|null; reason: string; rtt_ms: number|null }
type CommandResult = { command: Command; ack: { ok: boolean; reason?: string; rtt_ms: number } | null; job_id?: string }

// Live state held in memory, updated by ingest
type LiveState = { device_id: string; cluster_id: number|null; online: boolean; claim_state: string;
                   mode: string; state: string; job_id: string; fault: {code:string; message?:string; since:string}|null;
                   config_version: number; schedule_version: number; buffer_len: number; fw_version: string;
                   telemetry: Telemetry|null;   // last protocol.Telemetry as received
                   last_seen: string|null; received_at: string|null; latency_ms: number|null /* received_at - telemetry.ts */ }
type TelemetryPoint = { ts: string; seq: number|null /* null for bucketed */; pressure_bar: number|null; pressure2_bar: number|null; ec: number|null; ph: number|null;
                        water_temp_c: number|null; replayed: boolean; state?: string; b8_relays?: string; e8_relays?: string }
```

## Endpoints

| Method | Path | Body / query | Response |
|---|---|---|---|
| POST | `/auth/login` | `{username, password}` | same as `/me` + Set-Cookie |
| POST | `/auth/logout` | – | `204` |
| GET | `/me` | – | `{id, username, role, tenant: {id, name} | null}` |
| GET | `/tenants` | superadmin | `{items: {id, name, created_at}[]}` |
| POST | `/tenants` | superadmin; `{name}` | `201 Tenant` |
| GET | `/users` | superadmin: all; admin: own tenant | `{items: {id, username, role, tenant_id, created_at}[]}` |
| POST | `/users` | `{username, password (8..72), role, tenant_id}`; an admin's users always go to its own tenant and cannot be superadmin | `201 User`; `409` username taken |
| PATCH | `/users/{id}` | `{password}` | `204` |
| DELETE | `/users/{id}` | – (not yourself) | `204` |
| POST | `/devices/hello` | `protocol.HelloRequest` (claim_key checked) | `protocol.HelloResponse` |
| GET | `/devices` | `?claim_state=pending` | `{items: Device[]}` |
| POST | `/devices/{id}/assign` | `{farm_id, cluster_name, greenhouse_names: string[]}` (1..N names, N = device greenhouses) | `Cluster`. Then sends `set_config` v1 and `sync_schedule`. |
| GET | `/devices/{id}/server-state` | – | `ServerState` (below) |
| GET | `/farms` | – | `{items: Farm[]}` |
| POST | `/farms` | `{name, address?, max_concurrent_pumps?, timezone?}` | `201 Farm` |
| PATCH | `/farms/{id}` | any subset of the Farm fields, plus `tenant_id` to hand the farm to a tenant | `Farm` |
| GET | `/farms/{id}/overview` | – | `{farm: Farm, clusters: {cluster: Cluster, live: LiveState, open_alarms: number, active_greenhouse_no: number|null}[]}` |
| GET | `/clusters/{id}` | – | `{cluster: Cluster, live: LiveState}` |
| PATCH | `/clusters/{id}/config` | `{name?, greenhouses?: {no,name,enabled}[], dosing_pairs?: {no,name,enabled}[], thresholds?: Partial<Thresholds>, floats?, telemetry?, circulation?: {enabled, recipe_id, rest_s, from_min, to_min}}` | `CommandResult` (bumps config_version, sends set_config) |
| POST | `/clusters/{id}/run-now` | `{greenhouse_no, recipe_id}` | `CommandResult` with `job_id` (the job row is created as `manual`) |
| POST | `/clusters/{id}/stop` | – | `CommandResult` |
| POST | `/clusters/{id}/reset-fault` | – | `CommandResult` |
| POST | `/clusters/{id}/ping` | – | `CommandResult` (`ack.rtt_ms`); `409 device_offline` when offline |
| GET | `/clusters/{id}/telemetry` | `?from&to&bucket` where bucket = `raw` (default if range ≤ 2 h), `10s`, `1m` (uses `telemetry_1m`), `1h` | `{items: TelemetryPoint[]}`. Bucketed points carry averages; `replayed` = any in the bucket. |
| GET | `/clusters/{id}/commands` | `?limit=50` | `{items: Command[]}` |
| GET/POST | `/recipes` | `?farm_id` / Recipe without id | list / `Recipe` |
| GET/PATCH/DELETE | `/recipes/{id}` | | `Recipe` / `204` (`409` if jobs reference it) |
| GET/POST | `/schedules` | `?cluster_id` or `?farm_id` / Schedule without id | list / `Schedule` |
| GET/PATCH/DELETE | `/schedules/{id}` | | |
| GET | `/schedules/preview` | `?farm_id&from&to` (default now → +48 h) | `{items: (Job & {conflict?: string})[], warnings: {job_id, kind: "shifted"|"overlap", message}[]}`. Same algorithm as the scheduler, so it includes pump-limit shifts. |
| GET | `/jobs` | `?cluster_id&greenhouse_id&state&from&to&limit` | `{items: Job[]}` |
| GET | `/jobs/{id}` | – | `{job: Job, steps: {step, ts}[], events: Event[], telemetry: TelemetryPoint[]}` (raw points inside [started_at−30 s, ended_at+30 s]) |
| GET | `/alarms` | `?state=open|closed&severity&cluster_id` | `{items: Alarm[]}`. open = `cleared_at IS NULL OR acked_at IS NULL`. |
| POST | `/alarms/{id}/ack` | `{note}` | `Alarm` |
| GET | `/healthz` | – | `200 ok` |

```ts
type ServerState = { device_id: string; cluster_id: number|null; online: boolean; claim_state: string;
                     status: object|null /* last protocol.Status */; telemetry: object|null /* last protocol.Telemetry */;
                     received_at: string|null; last_ping_rtt_ms: number|null;
                     config_version: number; schedule_version: number; /* the cluster's desired versions; device-reported ones are in status */
                     server_time: string }
```

## WebSocket `/api/v1/ws`

Cookie auth. A tenant user only ever receives its tenant's farms (no `device_pending`, no alarms of unassigned devices), whatever it subscribes to; farms handed to the tenant after connect show after a reconnect. After connecting, the client sends:
```json
{"op":"subscribe","farm_id":1}        // or {"op":"subscribe","cluster_id":3}; repeatable; {"op":"unsubscribe",...}
```
The server pushes envelopes:
```ts
type WsMsg = { type: "cluster_state"|"telemetry"|"job_update"|"alarm"|"device_pending"|"cmd_ack";
               farm_id: number|null; cluster_id: number|null; device_id: string;
               device_ts: string|null; received_at: string; pushed_at: string; data: any }
```
| type | data | sent to |
|---|---|---|
| `telemetry` | protocol.Telemetry (as received; replayed ones too) | subscribers of the farm/cluster |
| `cluster_state` | LiveState (on status change, online/offline) | farm/cluster |
| `job_update` | Job | farm/cluster |
| `alarm` | Alarm (raised, cleared or acked) | farm/cluster (alarms without a cluster go to everyone) |
| `device_pending` | Device (new, a pending device's status/online changed, or just assigned: `claim_state:"assigned"` means remove it from "Chờ gán") | **all** clients |
| `cmd_ack` | Command | farm/cluster |

Latency budget: ingest pushes to WS **before** the DB write (the DB write is batched off the hot path). Each client has a bounded send buffer; on overflow the oldest telemetry messages are dropped, other types are never dropped. Server ping every 20 s.
