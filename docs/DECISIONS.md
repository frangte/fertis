# Decisions

One line each: decision — reason. Spec = docs/SPEC.md. Agents report theirs; the orchestrator merges them here.

## Wave 0 (contracts)
- Repo root is the working folder, Go module path `ferti` — the spec's `ferti/` is the repo itself; no remote is known yet.
- Order is realtime path first (device → EMQX → ingest → WS → UI) — the user asked for it; PROGRESS still records M1–M7.
- Bit strings: char[0] = channel 1 — the spec's sample values fit neither ordering; left-to-right R1..R8 is easiest to read.
- DI bits are logical "condition present" (NC safety contacts inverted in hal) — a single meaning for fw, server and UI.
- Telemetry readings are `*float64`, `null` when the sensor is faulted — never send a fake number for a broken sensor.
- `ScheduleJob` carries recipe `ec_min/ec_max/ph_min/ph_max/stop_on_ec` — the device needs them for the EC/pH interlock while offline.
- Extra thresholds (`p_idle_bar, t_stop_s, t_mismatch_ms, t_overhead_s, ec_rise_min, sensor_lo/hi_ma`) are optional with defaults — the spec says not to hard-code parameters.
- `seq` is one counter across all device→server messages — the simplest strictly increasing sequence; dedupe uses `(device_id, seq, ts)`.
- Telemetry/events unique key is `(device_id, seq, ts)`, not `(device_id, seq)` — TimescaleDB requires the time column in unique indexes; replays keep the original ts.
- Backend reads retained `status` with a one-off plain subscription at boot — shared subscriptions don't receive retained messages.
- EMQX hook responses must carry `Content-Type: application/json` — verified: EMQX denies otherwise.
- Version rule: equal version → ack ok (idempotent resend), older → `stale_version` — lost acks lead to resends.
- `run_now` validates PRECHECK synchronously and the ack reflects it — the user sees why a run was refused right away.
- `stop` = dosing off → PUMP_STOP → CLOSE_ZONE, job `cancelled` — never close the outlet with the pump running; stopping chemicals first is the safe order.
- Late device events may move a `missed` job to running/done — the device ran it offline; the alarm stays for the record.
- Backend accepts `Authorization: Bearer $ADMIN_TOKEN` besides the cookie — the simulator and e2e need non-browser access.
- Command REST endpoints wait ≤ 5 s for the ack and return it — simpler UI and e2e; the 30 s no-ack alarm is separate.
- Default farm timezone `Asia/Ho_Chi_Minh`; schedules store local `start_time` — farmers think in local time.
- `relay` hub API = software relay request through fw interlocks (Auto mode) — gives criterion 9 ("close zone while pump runs is refused") a testable path; `switch` = physical hand switch, Manual mode only.
- Switching to Manual during a job ends it as `failed` with `fault_code: manual_override`, no latched fault — the operator took control deliberately.
- Sim device clock = host wall clock — sims and server run on one machine; skew injection is out of scope.
- `make up` runs the full stack; `make infra` runs only emqx + db with hooks pointed at a host server — fast backend iteration.
- EMQX 5.8.6 — the last Apache-licensed 5.x line.

## Wave 1 — device core (A)
- The E8v3 drops its coils after 1 s without Modbus traffic (`e8_safe_timeout_s`) — fail-safe; check this on the real board.
- The FAULT relief valve stays open after `t_relief` until DI1 shows the pump stopped; closing a zone is refused while R6 or DI1 is on — a welded contactor must never run against a closed outlet.
- Overpressure usually latches as `pressure_switch` (4.5 bar mechanical switch, ~0.68 s) before the fw trip (4.0 bar for 400 ms) — both Khẩn, pump off ≤ 1 s.
- With the pump off, a closed line leaks slowly (τ 20 s) — otherwise the pressure switch could never reset after a deadhead.
- Pressure after the pump drops with filter clog; suction stops above ~50 % clog and low pressure trips around 60 %.
- DI safety faults and overpressure latch in Manual mode too; contactor-mismatch is checked in Auto only, idle included.
- A scheduled job that came due before boot is never started; one that comes due during a short wait condition (busy, pressure not idle, interlock) waits ≤ 5 min; other reasons fail it at once with `job_done{failed}`.
- Greenhouses and dosing pairs missing from config are invalid, as are greenhouse numbers above the physical count — the server must send the full lists.
- A broken pressure sensor while idle is a warning; while pumping it latches.
- Acks are buffered offline like events. Seq is persisted as a high-water mark in blocks of 1000 (a flash-wear pattern; gaps allowed).
- `reset_fault` is refused while DI1 shows the pump running uncommanded, while pressure > `p_trip`, or during relief.
- Switching to Manual turns every fw output off except R7.
- `RequestRelay` uses 1-based channels; R7 is refused (fault logic owns it); spares are free; other requests during a job get `busy`, except closing a zone, which gets `pump_running`.

## Wave 1 — backend (B)
- HTTP starts before MQTT — EMQX authenticates the backend's own client through the hook.
- DB writes are batched every 250 ms or 500 rows with `ON CONFLICT DO NOTHING`; status/ack/event DB work runs on one serial worker so paho never blocks.
- Assign sends only `set_config`; `sync_schedule` follows the device's next status (the version-behind rule) — avoids a duplicate send.
- An older replayed telemetry is stored but never overwrites the live state.
- The LWT flips only `online`; mode, state and fault are kept.
- When the DB is down, a fully failed batch is kept for retry (cap 50k rows); a full 20k queue drops new rows with an error log.
- A WS client is cut off at 1024 queued messages, since non-telemetry messages are never dropped.
- `active_greenhouse_no` comes from the first energized zone bit in the latest telemetry.
- Added the `jackc/puddle/v2` dependency — required by pgxpool and goose's pgx driver.

## Wave 1 — management UI (C)
- React Router v7 (`react-router`), ECharts through `echarts/core` with only the needed parts, one redraw per animation frame.
- The Vite proxy keeps the browser's Host header (no `changeOrigin`) so the backend's WS origin check passes.
- Telemetry merge dedupes by seq, else by device ts; replayed points fill the chart but never overwrite live readings or latency.
- One shared WS with ref-counted subscriptions; after a reconnect it re-subscribes and refetches 15 min once to close the gap.
- The selected farm is kept in localStorage; native `<dialog>`; `VITE_MOCK=1` dev mock, not in the production bundle.

## Wave 1 — simulator runtime (D)
- MQTT clean session: commands sent while offline are dropped (a late `run_now` must never run); the 30 s no-ack alarm covers it.
- Process exit cuts the socket like a power loss, so the LWT fires.
- `fw.hang` stops fw ticks while the physics keeps running; the hardware safety chain stays active.
- A watchdog reset also drops the network, like a real chip reset.
- Compare-panel numbers use the last telemetry the device produced; state/mode/bits/versions are compared live.
- run-now-server finds the cluster via server-state and defaults to the farm's first recipe; the hub waits 12 s for that reply (3 s otherwise).
- The hub refuses a duplicate peer id.

## Wave 1 — simulator 3D UI (E)
- three.js r187 vendored unmodified; an import map resolves `three` for the flat `vendor/three/addons/`.
- Pressure labels show the controller's reading (from `ai_ma`); the mechanical gauge needle shows true plant pressure.
- Dense labels use short titles (B1–B10 tanks, Q1–Q10 flowmeters, C1–C5 pairs); full names are in the tooltip and popover.
- While dragging, the override slider sends every 120 ms so the server chart follows live (criterion 3).
- In Auto, clicking a hand switch only shows a "Manual mode only" toast.
- The UI clears its logs on WS (re)connect because the hub resends history; the selected device is kept in the URL hash.

## Gate 1 (integration)
- EMQX starts after the server (`depends_on: server healthy`) — EMQX marks the HTTP auth resource down if the hook is unreachable at boot and rechecks only every ~15 s; `make infra` uses `--no-deps`.
- Healthchecks use 127.0.0.1 — `localhost` resolves to ::1 in Alpine, while Vite listens on IPv4.

## Wave 2 — device core and scenarios (A)
- A due job is never started more than 5 min after its `start_at`, even after a tick gap or clock jump (`late_start`) — found live: after host sleep, sims started overdue jobs and broke the farm pump limit.
- Reset during the FAULT relief window answers `relief_in_progress` — a specific reason the UI can explain.
- Scenarios leave their faults/overrides in place when finished (the UI keeps showing the cause); `clear` removes them; only `estop` (released after 5 s) and `rs485_e8_lost` (restored after 20 s) undo themselves.
- Each scenario has a timeout ending in a ⚠ narration; waiting for a job gives up after 20 min.
- `contactor_stuck` = welded contactor (the dangerous case); it latches only when fw cuts R6 at the end of FLUSH.
- `pressure_open_wire` does not wait for a job; running → latched fault, idle → warning and every start refused.
- Overpressure scenarios usually latch `pressure_switch` before `overpressure` — both Khẩn; e2e accepts any critical alarm.

## Wave 2 — backend (B)
- Estimated job time = pre + dose + flush + t_valve + t_rise + t_stop + 30 s margin.
- Scheduled job id `j-YYYYMMDD-HHMM-cNN-gN-sS` from the planned local time and schedule id — re-planning is idempotent.
- Only future, not-yet-started scheduled jobs are replaced; running and due jobs keep their pump slot.
- Placement is greedy in planned order; a job that doesn't fit moves to the earliest end among overlapping jobs, rounded up to the second; the limit counts the whole farm, and one job per cluster.
- Schedules on disabled greenhouses produce no jobs; a recipe edit re-sends the schedule to clusters with future jobs using it; run-now triggers re-planning.
- Jobs become `synced`, and refused run-nows `failed`, when the ack is recorded — late acks count too.
- Alarm dedupe key = device + code + job (each missed job gets its own alarm); `Notifier` receives raised/cleared/acked.
- `POST /recipes` and `/schedules` return 201; PATCH merges (null clears a nullable bound); `/schedules/preview` range ≤ 14 days; `GET /jobs` also accepts `farm_id`.

## Wave 2 — management UI (C)
- Command buttons are never disabled by state: the device decides and the UI shows its reason (criterion 9 is visible from the UI).
- WS `job_update`/`alarm`/`cmd_ack` refetch the affected lists; telemetry never refetches.
- Alarm toasts bottom-right, at most 3 + "+N"; sound by WebAudio (no asset); repeat every 5 min until acked.
- Replayed data in job charts = amber band + dashed line.

## Wave 2 — simulator runtime (D)
- `clear` means back to normal: power restored, network up, fw unstuck.
- A peer whose hub link lasted > 500 ms binds immediately; shorter links back off 1–5 s (no tight loop on a duplicate-id rejection). The hub closes its listener before its peer sockets on shutdown (a fast peer could re-join a dying hub). Failover measured at ~60 ms.
- A finished scenario stays in `Snapshot.scenario` until the next one starts.

## Wave 2 — 3D UI (E)
- Hand switches send `/relay` (fw-checked) in Auto and `/switch` (physical) in Manual.
- Labels are decluttered by priority: anything with a fault or override always shows, active beats idle.
- UI reconnect retry capped at 1 s so a failover stays well under 5 s.

## Wave 3 (e2e)
- `scripts/e2e.sh` runs its own sims (run-unique ids) on hub port 7077 and its own farm — it never touches dev sims on 7007, and reruns need no cleanup.
- e2e runs under `caffeinate -i` — a sleeping laptop pauses the sims and breaks real-time checks.
- Backend paho client uses a 5 s connect timeout — the default 30 s left the server disconnected for 30 s on a cold `make up` (first SYN to a still-booting EMQX was dropped); found by e2e criterion 2.

## Multi-tenant SaaS (2026-12-10)
- Tenant = customer (nhà vườn) that owns farms; `farms.tenant_id` NULL = not handed out yet, superadmin only — no backfill needed.
- Users are DB rows with role superadmin/admin/member; no admin in env/config. First superadmin via `server setuser` (create-or-reset, password on stdin) — also the recovery path.
- `ADMIN_TOKEN` removed: a config token with full rights would bypass the users table. Simulator and e2e log in as the superadmin (cookie jar).
- Scope is checked in the handlers (`inFarm`, tenant filter on list queries), other tenants' ids are 404; role gates are route groups (403).
- Session cookie still carries the username; the user is reloaded per request, so deleting a user logs it out at once. A password change does not end other sessions (would need `password_changed_at`).
- Members have no Stop button — the user's call: members only view and ack alarms.

## Farm is the tenant, products, pre-registered devices (2026-12-11)
- Replaces the tenant part above: "nhà vườn → trang trại → assign" was too confusing. A farm (trang trại) is the customer; `users.farm_id`; the `tenants` table is gone (migration 00005 moves each user to its tenant's first farm).
- Grouping inside a farm is a `labels` table (admin-managed, one label per cluster, `ON DELETE SET NULL`), not several farms.
- `products` = the smartfarm kits sold (code, components JSON, fw_version); the current firmware file lives in `product_firmware` (BYTEA, one per product, ≤ 16 MiB) so product lists never read binaries.
- Devices are registered by the superadmin before shipping (`POST /devices`: id + product + farm). That creates the cluster with defaults in the same transaction; there is no "Chờ gán" step and no `device_pending` WS message. Hello keeps the shared claim key and also refuses unknown ids (403). The device's farm comes from `clusters.farm_id` (1:1), not a copy on `devices`.
- A device still `pending` from before (hello inserted rows) can still be registered; `make sims` needs its ids registered first.

## Circulation (2026-12-10)

- The cycle runs on the device, from `set_config`, not as server jobs. It keeps running when offline. It needs no ~230 job rows a day per cluster and no ~460-job `sync_schedule` (too big for an ESP32).
- Each run is a recipe (pre, dose, flush). The server copies the recipe into `circulation.job` on every `set_config`. A recipe edit bumps the `config_version` of clusters that use it (the device's next status re-sends). A recipe used by a circulation cannot be deleted (409).
- "Connected" greenhouse = enabled in the cluster config. Rotation: each greenhouse rests `rest_s` after its own run.
- Scheduled jobs go first (the farm pump limit is gone, see 00004).
- No greenhouse starts within its `rest_s` of boot (no surprise pump start after power returns) or of a manual stop (so run-now can get the rig). Run-now during a circulation run gets `busy`: stop first.
- The window is in local time, with `utc_offset_s` from the farm timezone at send time. A DST change applies at the next `set_config`.
- Per greenhouse (2026-12-15): `circulation.greenhouses[]` can exclude a greenhouse (`off`) without disabling it, or give it its own `rest_s` and window. The recipe stays per cluster. A device that ignores the field runs every enabled greenhouse on the cluster values.

## Repeating schedules replace circulation; Telegram; labels hidden (2026-12-16)

- Real use is 5–6 runs a day per greenhouse (~30 jobs/day per cluster, ~60 per 48 h `sync_schedule`), not the ~46/day the circulation note above assumed, so repeats are server-side schedule jobs again: `schedules.runs` (1..24) starts spread evenly from `start_time` to `end_time`, both included, rounded to the minute; same-day only (no midnight wrap). Days of week, validity dates, multiple windows and recipes per cluster all come free from the scheduler.
- `schedules.greenhouse_id` NULL = every enabled greenhouse; they share the pump, so `Plan()` runs them back to back.
- Trade-off accepted: like any schedule, repeats stop when a device is offline beyond the 48 h horizon (device circulation kept running).
- Device circulation leaves the UI (cluster config and schedule page). Migration 00006 switched every enabled circulation off and bumped `config_version`. Protocol and firmware keep the feature, unused. A recipe referenced only by a disabled circulation can be deleted.
- New schedules default to valid today → +7 days (user's call); the list marks expired ones "Hết hạn".
- Telegram: one shared Ferti bot (@fertis_smart_farm_bot), token in env `TELEGRAM_BOT_TOKEN` (never in the DB or browser). The bot messages people, not a farm chat id: Telegram lets a bot write only to someone who pressed Start, so each user taps "Kết nối Telegram" (a one-time `t.me/<bot>?start=<code>`, 10 min, in memory) and the server, long-polling `getUpdates`, stores `users.telegram_chat_id` (migration 00007; the per-farm chat id of 00006 is dropped). New alarms go to every linked user of the farm plus every linked superadmin. Only newly raised alarms are sent; labels come from `web/src/locales/vi.json` via `go:embed`. Only one process may poll a token: dev servers need their own bot.
- Labels are hidden from the web UI only; the `labels` table and API stay.

## Plain water (2026-12-18)
- A plain-water recipe is `dosing_pair = 0`, with `pre_s` as the watering time and `dose_s = flush_s = 0`. It is a recipe, not a separate command, so schedules, run-now and circulation work unchanged and the protocol gets no new field (00008 relaxes the CHECKs).
- The device skips `DOSING`/`FLUSH`: `PRE_WATER` goes straight to `PUMP_STOP`. No EC/pH or "EC did not rise" checks, since those only run in `DOSING`.
- Precheck still needs RS485 to E8 alive, to be sure every pair is off (the safer choice). A broken E8 therefore blocks plain watering too.

## Greenhouses chain on real run time (2026-12-18)
- The planner gives each greenhouse of a run a slot from the recipe's worst case (`pre+dose+flush` + valve/rise/stop + 30 s), but a run usually ends sooner (a 25 s recipe: 78 s slot, 30 s real), so greenhouses idled between runs and a fixed slot read as "+1 minute".
- `ScheduleJob.earliest_at` = the job's planned time when the planner pushed it back. The device starts it as soon as the pump frees up, in list order, so each greenhouse follows the previous one's real end whatever the recipe. Chaining on the device keeps working offline and needs no round trip per greenhouse.
- `start_at` stays the estimate: the planner still uses it for conflicts and the UI shows it as "~HH:MM". The 5-min grace still counts from it, so a late start is never later than before. A job that came due while the device was off keeps the boot rule.
