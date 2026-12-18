# MQTT protocol (device ↔ server contract)

Source of truth in code: `pkg/protocol`. Change both together; never rename a topic or field on one side only.

## Conventions

- Topic prefix `ferti/{device_id}/`. `device_id` matches `^[A-Za-z0-9][A-Za-z0-9_-]{2,63}$`.
- JSON, UTF-8. Times are RFC3339 **with milliseconds** (`2026-12-10T06:02:05.120+07:00`); receivers accept any RFC3339.
- Units: bar, mS/cm, °C, L/min, seconds unless the field name says `_ms`.
- Every device→server message carries `seq` (strictly increasing, persisted across reboots; gaps allowed) and the device clock time (`ts`, or `device_ts` in acks).
- Payloads contain only what a real controller can measure. Tank levels and suction-line flows are simulation truth and **never** appear here.
- Bit strings (`b8_relays`, `e8_relays`, `di`) are 8 chars, **char[0] = channel 1** (R1 / DI1), `1` = on/asserted. (The §7 sample values in SPEC.md are illustrative only.)
- DI bits are logical: `1` means the named condition is present.

| DI | `1` means |
|---|---|
| DI1 | contactor aux closed (pump running) |
| DI2 | thermal relay tripped |
| DI3 | e-stop pressed |
| DI4 | selector at **Auto** (`0` = Manual) |
| DI5 | mechanical pressure switch tripped |
| DI6, DI7 | tank-low float (tank number from `floats` config) |

## Topics

| Topic | Dir | QoS | Retained |
|---|---|---|---|
| `status` | dev→srv | 1 | yes; LWT = `{"online":false}` (retained) |
| `telemetry` | dev→srv | 0 (1 when `replayed`) | no |
| `event` | dev→srv | 1 | no |
| `cmd` | srv→dev | 1 | no |
| `cmd/ack` | dev→srv | 1 | no |

Devices must check the SUBACK of `cmd`: a refused subscription (`0x80`, e.g. while the backend and its ACL hook restart) has to be retried, or the device stays online but never receives commands.

Backend subscribes with shared subscriptions `$share/backend/ferti/+/{status,telemetry,event,cmd/ack}`.
Shared subscriptions do not receive retained messages, so at startup the backend also subscribes once to plain `ferti/+/status` to read the retained snapshot.

## status

Published on every (re)connect, on every mode/state/fault/claim/version change, and every 60 s.

```json
{"seq":120,"ts":"2026-12-10T06:00:00.000+07:00","online":true,"fw_version":"0.1.0","model":"B8+E8v3-sim",
 "mode":"auto","state":"IDLE","claim_state":"assigned","config_version":3,"schedule_version":42,"buffer_len":0}
```
`fault` (present only while the FAULT lock is latched): `{"code":"overpressure","message":"...","since":"...","job_id":"..."}`. `job_id` = running job.

## telemetry

Sent every `telemetry.running_ms` (2 s) while a job runs, every `idle_ms` (60 s) when idle, **and immediately** when any relay/DI bit changes or a reading moves past its deadband since the last sent value (pressure 0.05 bar, EC 0.05, pH 0.05). At most 5 messages/s (≥ 200 ms apart).

```json
{"seq":10234,"ts":"2026-12-10T06:02:05.120+07:00","mode":"auto","state":"DOSING","job_id":"j-20261210-0600-c03-g2",
 "pressure_bar":2.47,"pressure2_bar":2.31,"ec":1.82,"ph":6.12,"water_temp_c":27.3,
 "b8_relays":"01000100","e8_relays":"00100000","di":"10010000","ai_ma":[0,0,7.95,7.70],"rs485":{"e8":true,"probe":true}}
```
A reading is `null` when its sensor is faulted (4–20 mA outside 3.6–21 mA, or probe offline). `ai_ma` always carries the raw current.

## event

```json
{"seq":10240,"ts":"...","type":"job_step","job_id":"j-...","data":{...}}
```

| type | data |
|---|---|
| `job_step` | `{step, prev, greenhouse, dosing_pair}`. Sent on entering each step (`PRECHECK` … `CLOSE_ZONE`, and `FAULT`). |
| `job_done` | `{result: done\|failed\|cancelled\|interrupted, fault_code?, started_at?, ended_at}` |
| `alarm_raised` | `{code, severity, latched, message?, value?}`. `latched=true` means the device is now in the FAULT lock. |
| `alarm_cleared` | `{code}` (warnings when the condition ends; latched alarms when `reset_fault` succeeds) |
| `mode_changed` | `{mode, prev}` |
| `boot` | `{reason: power_on\|power_loss\|watchdog, fw_version, interrupted_job_id?}`. With `interrupted_job_id`, a `job_done{result:"interrupted"}` follows. |
| `buffer_replayed` | `{count, first_seq, last_seq}` after the SD buffer is fully drained |

Alarm codes and default severities: `protocol.DefaultSeverity`.
Latched (FAULT): `overpressure, pressure_switch, estop, thermal, no_pressure_rise, low_pressure, contactor_mismatch, pressure_sensor_fault, job_timeout`.
Warnings: `probe_fault, ec_out_of_range, ph_out_of_range, ec_no_rise, tank_low, rs485_e8_lost, job_interrupted, watchdog_reset`.
Server-raised (never sent by devices): `device_offline, job_missed, cmd_no_ack`.

## cmd and cmd/ack

Every command is acked exactly once: `{"seq":..,"cmd_id":"c-8812","ok":true,"device_ts":"..."}` or `ok:false` with a `reason` from `protocol.Reason*`.

| type | fields | device behaviour |
|---|---|---|
| `set_config` | flat `DeviceConfig` (must list **every** greenhouse of the cluster and all 5 dosing pairs; unlisted ones are invalid on the device): `config_version, greenhouses[], dosing_pairs[], floats, thresholds, telemetry, circulation` | Applies only when `config_version` > held (equal → `ok:true`, older → `stale_version`). The first applied config moves `claim_state` to `assigned`. Persisted to flash. |
| `sync_schedule` | `schedule_version, jobs[]` (next 48 h; full replacement; a missing `jobs` key = empty list) | Rejected with `not_assigned` while pending. Same version rule. Persisted to flash. |
| `run_now` | `job` (a ScheduleJob without `start_at`) | Validates synchronously (assigned, auto, no latched fault, no running job, greenhouse and pair valid and enabled, pressure < `p_idle_bar`, sensors OK, E8 alive). `ok:true` means PRECHECK passed and the job started. |
| `stop` | `job_id?` | Graceful: dosing pair off → PUMP_STOP → CLOSE_ZONE; `job_done{result:"cancelled"}`. `no_job` if idle. |
| `reset_fault` | — | Clears the FAULT lock only if no safety input (DI2/DI3/DI5) is still asserted and the pressure sensor is healthy; otherwise `safety_input_active` / `sensor_fault`. `no_fault` if not latched. |
| `ping` | — | `ok:true` immediately; the server computes RTT. |

`ScheduleJob`:
```json
{"job_id":"j-20261210-0600-c03-g2","start_at":"2026-12-10T06:00:00+07:00","greenhouse":2,"dosing_pair":3,
 "pre_s":60,"dose_s":300,"flush_s":120,"ec_min":1.2,"ec_max":2.2,"ph_min":5.5,"ph_max":6.8,"stop_on_ec":true}
```
`ec_min..stop_on_ec` are optional extensions (recipe thresholds the device needs for the EC/pH interlock).

`earliest_at` (optional, before `start_at`): the server pushed the job back behind another one on the same pump (the next greenhouse of an "all greenhouses" run, or another schedule), so `start_at` is only its estimate. The device starts it from `earliest_at` as soon as it can (idle, pressure idle), taking due jobs in list order (the server sends them by `start_at`). The 5-min start grace still counts from `start_at`. An `earliest_at` that came while the device was off is ignored (the job keeps `start_at`). Older firmware ignores the field and waits for `start_at`.

Plain water: `dosing_pair:0` with `dose_s:0, flush_s:0` and `pre_s` > 0 (the watering time). Steps are `PRECHECK, OPEN_ZONE, PUMP_START, PRE_WATER, PUMP_STOP, CLOSE_ZONE`, and no pair ever opens. Any other mix with pair 0, or `dose_s:0` with a pair, is rejected with `bad_payload`. Firmware older than this rejects pair 0 with `invalid_pair`.

`thresholds` beyond the spec's nine (all optional, defaults in `protocol.DefaultThresholds`): `p_idle_bar` 0.3, `t_stop_s` 10, `t_mismatch_ms` 1000, `t_overhead_s` 120, `ec_rise_min` 0.1, `sensor_lo_ma` 3.6, `sensor_hi_ma` 21.

## Offline behaviour

- While MQTT is down, telemetry and events go to the SD buffer (`data/{id}/buffer.jsonl`) with `replayed:true` and their original `seq`/`ts`. Acks cannot happen offline (no commands arrive).
- On reconnect: publish `status`, then drain the buffer in order (QoS1), then `buffer_replayed`. New live messages are queued behind the buffer to keep `seq` order.
- The server dedupes on `(device_id, seq, ts)`.
- SD line format (device-internal, one JSON object per line): `{"t":"<topic suffix>","s":<seq>,"p":<payload>}`.
- MQTT uses a clean session: commands sent while the device is offline are dropped (a late `run_now` must never run); the server's 30 s no-ack alarm covers it.

## Provisioning (HTTP, before MQTT)

`POST /api/v1/devices/hello` `{id, claim_key, model, fw_version, greenhouses}` → `{mqtt_url, mqtt_username, mqtt_password, claim_state}`.
The id must have been registered by a superadmin first (`POST /api/v1/devices`, before shipping); an unknown id gets `403` even with the right claim key.
Each successful hello rotates the MQTT password (only its bcrypt hash is stored). The device saves the result to `data/{id}/creds.json` and calls hello again only if the file is missing or the broker rejects its credentials.
On every `status` whose `config_version`/`schedule_version` is behind the server's, the server re-sends `set_config`/`sync_schedule`.

`circulation` = `{enabled, job, rest_s, from_min, to_min, utc_offset_s, greenhouses?}` (plus `recipe_id`, server side). `greenhouses` = `[{no, off?, rest_s, from_min, to_min}]`, at most one entry per greenhouse: `off:true` skips that greenhouse; otherwise its `rest_s` and window replace the cluster's for that greenhouse. A greenhouse without an entry uses the cluster's values. While idle, in Auto, with no fault, the device runs `job` (a ScheduleJob from the recipe: `dosing_pair, pre_s, dose_s, flush_s`, EC/pH bounds) on its enabled greenhouses in turn. A greenhouse is due inside its window, `rest_s` after its last run ended. A greenhouse does not start within its `rest_s` of boot or of a `stop`, nor when a scheduled job starts before the run could end (`pre+dose+flush+t_overhead_s`). The local window is `[from_min, to_min)` minutes after midnight at `utc_offset_s`, and may wrap midnight; equal values mean all day. Runs have job ids `circ-g{n}-{YYYYMMDD-HHMMSS}` (UTC). They emit the usual `job_step`/`job_done`, are not in the server's jobs table, and are never added to the device's done list.

## EMQX hooks

`POST /internal/emqx/auth` and `/internal/emqx/acl`, header `x-ferti-hook-secret: $EMQX_HOOK_SECRET`.
Responses must be `200` with `Content-Type: application/json` (EMQX ignores other content types and denies):
auth `{"result":"allow"|"deny","is_superuser":bool}`, acl `{"result":"allow"|"deny"}`.
Devices may only publish/subscribe `ferti/{username}/#`, and the clientid must equal the username. `MQTT_SUPERUSER` is a superuser (ACL bypassed).
