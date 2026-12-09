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
