# Backend REST + WebSocket contract (`/api/v1`)

Shared by `internal/server/api` (agent B) and `web/` (agent C). Types use TypeScript notation; the Go structs mirror them with the same JSON names.
Times are RFC3339 strings, ids of farms/clusters/... are numbers, device and job ids are strings.

## Conventions

- Auth: a session cookie `ferti_session` (HttpOnly, SameSite=Lax, HMAC-signed, 7 days) set by `POST /auth/login`. Users live in the `users` table (bcrypt); the first superadmin is created with `make superadmin` (`server setuser`). Everything except `/auth/login`, `/devices/hello`, `/healthz` and `/internal/*` requires auth (`401`).
- Tenancy: a farm (trang trại) is the customer; each admin/member belongs to exactly one farm (`users.farm_id`). Roles:
  - `superadmin` — no farm, sees and does everything: farms (create with their first admin, edit), products, device registration.
  - `admin` — its farm: everything on clusters (config, label, run-now, stop, reset-fault, ping), labels, recipes, schedules; manages admin/member accounts of its farm.
  - `member` — its farm: read only, plus `POST /alarms/{id}/ack`.
  A route outside the role is `403 forbidden`; an id from another farm is `404 not_found` (existence does not leak). List endpoints only return the farm's rows.
- Errors: HTTP 4xx/5xx with body `{"error":{"code":"not_found","message":"..."}}`. Codes: `bad_request, unauthorized, not_found, conflict, device_offline, timeout, internal`.
- Lists return `{"items":[...]}`.
- Commands (run-now, stop, reset-fault, ping, PATCH config) publish MQTT and **wait up to 5 s for the ack**, then return `CommandResult`. A missing ack returns `ack: null` (not an error); the 30 s no-ack alarm is raised separately.
- Dev: Vite proxies `/api` (including the WS upgrade) to `VITE_API_PROXY` (default `http://localhost:8080`), so the cookie is same-origin.

## Types

```ts
type Farm = { id: number; name: string; address: string; timezone: string }
type Device = { id: string; claim_state: "pending"|"assigned"; model: string; fw_version: string; greenhouses: number;
                first_seen: string; last_seen: string|null; online: boolean;
                product_id: number|null; product_name: string|null;
                cluster_id: number|null; cluster_name: string|null; farm_id: number|null; farm_name: string|null }
type Label = { id: number; farm_id: number; name: string }
type Product = { id: number; code: string; name: string; description: string; fw_version: string;
                 components: {name: string; qty: number}[]; created_at: string;
                 firmware_filename: string|null; firmware_sha256: string|null; firmware_size: number|null; firmware_uploaded_at: string|null }
type Greenhouse = { id: number; cluster_id: number; no: number; name: string; enabled: boolean }
type Cluster = { id: number; farm_id: number; device_id: string; label_id: number|null; name: string; config_version: number;
                 schedule_version: number; config: DeviceConfig; greenhouses: Greenhouse[] }
type DeviceConfig = /* protocol.DeviceConfig: config_version, greenhouses[], dosing_pairs[], floats, thresholds, telemetry */
type Recipe = { id: number; farm_id: number; name: string; dosing_pair: number; pre_s: number; dose_s: number; flush_s: number;
                ec_min: number|null; ec_max: number|null; ph_min: number|null; ph_max: number|null; stop_on_ec: boolean }
/* dosing_pair 0 = plain water: pre_s (1..7200) is the watering time; the server zeroes dose_s/flush_s, clears EC/pH and stop_on_ec. */
// runs > 1: starts spread evenly from start_time to end_time, both included (06:00–16:00 × 5 → 06:00 08:30 11:00 13:30 16:00),
// rounded to the minute; end_time > start_time (same day) and null when runs = 1. greenhouse_id null = every enabled
// greenhouse of the cluster; they share the pump, so the planner runs them back to back.
type Schedule = { id: number; cluster_id: number; greenhouse_id: number|null; recipe_id: number; start_time: "HH:MM";
                  end_time: "HH:MM"|null; runs: number /* 1..24 */;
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
| GET | `/me` | – | `{id, username, role, farm: {id, name} | null, telegram_bot: string /* the alert bot's @name, "" = Telegram off */, telegram_linked: boolean}` |
| POST | `/me/telegram/link` | any role | `{url}`: a one-time `https://t.me/<bot>?start=<code>` (10 min). Pressing Start in it links the caller's Telegram chat; the bot then sends every new alarm of the caller's farm (superadmins: every farm). `503` no `TELEGRAM_BOT_TOKEN`; `502` Telegram unreachable |
| POST | `/me/telegram/test` | any role | `204` sent; `400` not linked; `502` Telegram refused (body has its description); `503` no bot |
| DELETE | `/me/telegram` | any role | `204` unlinked |
| GET | `/users` | superadmin: all; admin: own farm | `{items: {id, username, role, farm_id, created_at}[]}` |
| POST | `/users` | `{username, password (8..72), role, farm_id}`; an admin's users always go to its own farm and cannot be superadmin | `201 User`; `409` username taken |
| PATCH | `/users/{id}` | `{password}` | `204` |
| DELETE | `/users/{id}` | – (not yourself) | `204` |
| POST | `/devices/hello` | `protocol.HelloRequest` (claim_key checked; the id must be registered, else `403`) | `protocol.HelloResponse` |
| GET | `/devices` | superadmin | `{items: Device[]}` |
| POST | `/devices` | superadmin; `{id, product_id, farm_id, greenhouses? (1..5, default 5)}` — registration before shipping | `201 Cluster`: created with it (name = id, greenhouses "Nhà 1..N", config v1). The device gets `set_config` at its first status. `409` id already registered. |
| GET/POST | `/products` | superadmin; `{code, name, description?, fw_version?, components?: {name, qty}[]}` | list / `201 Product`; `409` code taken |
| PATCH/DELETE | `/products/{id}` | superadmin; any subset of the POST fields | `Product` / `204` (`409` if devices use it) |
| PUT | `/products/{id}/firmware` | superadmin; raw file body (≤ 16 MiB), `?filename=` | `{filename, sha256, size}` (replaces the previous file) |
| GET | `/products/{id}/firmware` | superadmin | the file (`application/octet-stream`) |
| GET | `/devices/{id}/server-state` | – | `ServerState` (below) |
| GET | `/farms` | – | `{items: Farm[]}` |
| POST | `/farms` | superadmin; `{name, address?, timezone?, admin?: {username, password}}` — the admin account is created in the same transaction | `201 Farm`; `409` username taken (no farm is created) |
| PATCH | `/farms/{id}` | superadmin; any subset of the Farm fields | `Farm` |
| GET | `/farms/{id}/overview` | – | `{farm: Farm, labels: Label[], clusters: {cluster: Cluster, live: LiveState, open_alarms: number, active_greenhouse_no: number|null}[]}` |
| POST | `/labels` | admin; `{farm_id, name}` | `201 Label`; `409` name taken in the farm |
| PATCH/DELETE | `/labels/{id}` | admin; `{name}` | `Label` / `204` (its clusters lose the label) |
| PATCH | `/clusters/{id}/label` | admin; `{label_id: number|null}` (a label of the cluster's farm) | `{id, label_id}` — no config bump, the device never sees labels |
| GET | `/clusters/{id}` | – | `{cluster: Cluster, live: LiveState}` |
| PATCH | `/clusters/{id}/config` | `{name?, greenhouses?: {no,name,enabled}[], dosing_pairs?: {no,name,enabled}[], thresholds?: Partial<Thresholds>, floats?, telemetry?, circulation?: {enabled, recipe_id, rest_s, from_min, to_min, greenhouses?: {no, off?, rest_s, from_min, to_min}[]}}` | `CommandResult` (bumps config_version, sends set_config) |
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
| GET | `/schedules/preview` | `?farm_id&from&to` (default now → +48 h) | `{items: (Job & {conflict?: string; end_at: string})[], warnings: {job_id, kind: "shifted"|"overlap", message}[]}`. Same algorithm as the scheduler, so it includes pump-limit shifts. `conflict` (and a warning) only when another schedule or a running job is in the way: the greenhouses of one "all greenhouses" run waiting for each other are `shifted` without a conflict. `end_at` = start_at + estimated duration. |
| POST | `/schedules/preview` | admin; `{schedule: Schedule without id, replace_id?: number, from, to}` (RFC3339, range ≤ 14 days) — the unsaved schedule is validated like POST `/schedules`, then planned with the farm's other schedules (`replace_id`, the one being edited, is left out). Nothing is stored. | same as GET; the draft's occurrences carry `draft: true` |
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

Cookie auth. A farm user only ever receives its own farm (no alarms of unassigned devices), whatever it subscribes to. After connecting, the client sends:
```json
{"op":"subscribe","farm_id":1}        // or {"op":"subscribe","cluster_id":3}; repeatable; {"op":"unsubscribe",...}
```
The server pushes envelopes:
```ts
type WsMsg = { type: "cluster_state"|"telemetry"|"job_update"|"alarm"|"cmd_ack";
               farm_id: number|null; cluster_id: number|null; device_id: string;
               device_ts: string|null; received_at: string; pushed_at: string; data: any }
```
| type | data | sent to |
|---|---|---|
| `telemetry` | protocol.Telemetry (as received; replayed ones too) | subscribers of the farm/cluster |
| `cluster_state` | LiveState (on status change, online/offline) | farm/cluster |
| `job_update` | Job | farm/cluster |
| `alarm` | Alarm (raised, cleared or acked) | farm/cluster (alarms without a cluster go to everyone) |
| `cmd_ack` | Command | farm/cluster |

Latency budget: ingest pushes to WS **before** the DB write (the DB write is batched off the hot path). Each client has a bounded send buffer; on overflow the oldest telemetry messages are dropped, other types are never dropped. Server ping every 20 s.
