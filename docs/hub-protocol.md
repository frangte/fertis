# Simulator hub protocol (port 7007)

Go types: `internal/sim/simapi`. Shared by `internal/sim/hub` + `cmd/simdevice` (agent D) and `internal/sim/web` (agent E).

## Roles

- Every `simdevice` process runs one cluster (plant + halsim + fw + MQTT link).
- The first process to bind `127.0.0.1:{-port}` becomes the **hub**: it serves the web UI, the REST API and `/ws`, and accepts peers on `/peer`. It is also a device itself (local, not through a socket).
- The other processes connect as **peers** to `ws://127.0.0.1:7007/peer?id={id}`. If the link drops after lasting > 500 ms, try to bind immediately (become hub), otherwise reconnect as a peer; shorter links back off 1–5 s with jitter (avoids a tight loop when the hub rejects a peer). The hub closes its listener before its peer sockets on shutdown.
- The UI reconnects to `/ws` with backoff and re-selects the last viewed device.

## Peer ↔ hub (`/peer`, JSON text frames, `simapi.Msg`)

| dir | type | fields |
|---|---|---|
| peer→hub | `hello` | `device_id` |
| peer→hub | `snapshot` | `device_id`, `data: Snapshot` (10 Hz) |
| peer→hub | `mqtt` | `device_id`, `data: MQTTLogEntry` (every tx/rx/buf) |
| peer→hub | `log` | `device_id`, `data: LogEntry` (scenario narration, fw notes) |
| hub→peer | `request` | `req_id`, `method`, `data` (the REST body) |
| peer→hub | `reply` | `req_id`, `data: Result` |

`method` ∈ `override | fault | scenario | relay | switch | reset | run_now_server`. The hub waits at most 3 s for a reply (12 s for `run_now_server`, which itself waits ≤ 5 s for the device ack), then returns `504`.
The hub keeps the last 200 MQTT log entries and the last 200 log entries per device, so a newly opened UI gets history.

## Hub REST

| Method | Path | Body | Response |
|---|---|---|---|
| GET | `/api/devices` | – | `DeviceSummary[]` |
| GET | `/api/devices/{id}/state` | – | `Snapshot` |
| GET | `/api/devices/{id}/mqtt-log` | `?topic=` | `MQTTLogEntry[]` (newest last) |
| POST | `/api/devices/{id}/override` | `OverrideReq {point, value\|null}` | `Result` |
| POST | `/api/devices/{id}/fault` | `FaultReq {name, on, params}` | `Result` |
| POST | `/api/devices/{id}/scenario` | `ScenarioReq {name}` | `Result` |
| POST | `/api/devices/{id}/relay` | `RelayReq {board, channel, on}`: software request through fw interlocks (Auto mode) | `Result` (`ok:false, reason:"pump_running"` etc.) |
| POST | `/api/devices/{id}/switch` | `SwitchReq {name, on}`: cabinet hand switch (effective in Manual only) | `Result` |
| POST | `/api/devices/{id}/reset` | – (cabinet reset button) | `Result` |
| POST | `/api/devices/{id}/run-now-server` | `RunNowServerReq {greenhouse_no, recipe_id?}`: calls backend `POST /api/v1/clusters/{cid}/run-now` with `Bearer $ADMIN_TOKEN` | `Result` (data = backend response) |

Unknown device → `404`; a peer that doesn't reply → `504`.

## Hub → UI (`/ws`)

On connect: `{"type":"devices","data":[DeviceSummary...]}`, then the stored logs for every device.
Then, continuously: `devices` (1 Hz and on any change), `snapshot` (10 Hz per device), `mqtt`, `log`. The UI sends nothing (all actions go through REST).

## Names

Override points, fault names and scenario names are the `Point*`, `Fault*`, `Sc*` constants in `simapi` (`%d` = 1-based index).
Faults with the `net.`, `power.` or `fw.` prefix are handled by the device runtime (D). All others go to `plant.SetFault` (A).
`scenario` runs `internal/sim/scenario` (API: `scenario.Start(name, Env)`, `Runner.Step()` every loop tick, `State()`, `Cancel()`; the runtime implements `Env`): a scenario only changes faults/overrides/environment and narrates each step into the log. It never starts a job.

## Compare panel

Once a second, each process calls `GET {api}/api/v1/devices/{id}/server-state` (Bearer `ADMIN_TOKEN`) and fills `Snapshot.compare`:
fields `state, mode, pressure_bar, ec, ph, b8_relays, e8_relays, di, config_version, schedule_version`.
Device = for numeric readings, the last telemetry the device produced (sent or buffered); state, mode, relay/DI bits and versions are compared live. Server = what the server holds. A numeric field matches within its deadband.
`lag_ms` = `received_at − telemetry.ts` of the server's last telemetry, plus the staleness if the device has sent a newer seq than the server holds.
`ok` = every field matches and `lag_ms < 2000`.
