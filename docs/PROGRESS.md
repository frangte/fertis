# Progress

## M1 – Foundation (Wave 0) — done 2026-12-09
- Repo, `go.mod` (all backend/sim deps pinned), docker-compose (EMQX 5.8.6 with HTTP authn/authz, TimescaleDB pg16, server, web), Makefile, `.env.example`.
- Migrations: full schema (§9.2) + hypertable, 90-day retention, `telemetry_1m` continuous aggregate (2 years). Up/down verified.
- `pkg/protocol`: every topic/payload, decoded against the §7 examples in tests.
- Contracts frozen: `docs/mqtt-protocol.md`, `docs/api.md`, `docs/hub-protocol.md`, `internal/sim/hal` (IO + fw ports), `internal/sim/simapi` (snapshot/fault/scenario names), API stubs for `plant`, `halsim`, `fw`.
- Verified by hand: EMQX → HTTP hook auth (allow, deny, superuser), ACL (own topic only, RC 135 otherwise), shared subscription, `host.docker.internal` under colima.

## M2 – Device core — done 2026-12-09 (Wave 1, agent A)
- `plant` (§5.2 physics + hardware safety chain), `halsim` (B8/E8v3/RS485 over plant), `fw` (state machine, every §5.3 interlock, schedule runner, SD buffer, seq, power-loss/watchdog boot).
- Tests: 15 `TestInterlock_*` (one per table row), a subtest per state-machine step, 3 headless end-to-end tests (full job relay order, stuck-closed zone → pump off ≤ 1 s and FAULT latched, power loss → relays off and job not resumed), 10 plant physics tests.

## M3 – Backend + MQTT — done 2026-12-09 (Wave 1, agents B, D)
- Server: EMQX hook (auth + ACL), hello/assign, ingest (WS push before DB, batched writes, retained status bootstrap), WS fan-out, auth (cookie + Bearer), farms/devices/clusters/telemetry/commands/ping/server-state.
- simdevice: provisioning + creds, paho link with abrupt-kill dialer (LWT), flash/SD files, 50 ms loop, watchdog, power.loss/net.down/fw.hang, compare poller.

## M4 – Hub + 3D UI — done (Waves 1–2, agents D, E, A)
- Hub/peer with election (takeover 1.05–1.47 s), REST + /ws per docs/hub-protocol.md, 3D scene, annotations, popovers, fault panel, connection/MQTT-log/compare panels.

## Gate 1 — realtime slice verified 2026-12-09 on `make up` (full compose)
- Criterion 1: `make sims N=3` → 3 devices pending after **1.2 s**.
- Criterion 2: assign → `set_config` ack RTT **8–11 ms**; device holds the new names ~0.2 s after assign; 3D UI shows "Nhà A1-1…5".
- Criterion 3: hub pressure override on a peer sim → telemetry pushed to a backend WS client in **33–54 ms**; compare panel green (lag ~128 ms, ~100 ms of it Docker-VM vs host clock offset); management UI sparkline follows.
- `go test ./...` green (12 packages with tests); web `npm run build` + vitest green.
- Wave 2: all 11 scenarios (`internal/sim/scenario`, headless table test per scenario) wired into the device loop; each verified live against a real job (agent D). Hub failover ~60 ms (3-process test), UI back in < 2 s.

## M5 – Scheduler + commands — done 2026-12-09 (Wave 2, agent B)
- 48 h job generation, farm pump limit + one job per cluster with shifting, idempotent re-planning, `sync_schedule` with versions, `synced` on ack, missed detection; run-now/stop/reset-fault/ping through the command bus; job state from device events.
- Firmware safety fix found live: never start a job > 5 min late (`late_start`), after host sleep the sims had broken the pump limit.

## M6 – Management UI — done 2026-12-09 (Wave 2, agent C)
- All 7 screens: login, overview (cards, sparklines, "Chờ gán" + assign), cluster detail (SVG rig, live chart, run/stop/reset/ping, thresholds/names, command log), schedule (week view, recurring, 48 h preview with synced badges and shift/overlap warnings), recipes, job history + detail (step timeline, chart with replayed band), alarms (open/closed, ack with note, reset).

## M7 – Alarms + e2e — done 2026-12-09 (Waves 2–3)
- Device and server alarm rules (offline > 5 min, missed job, no ack 30 s), dedupe/clear/latched-until-reset, `Notifier` interface (in-UI; Telegram/Zalo/SMS stubs); toast + WebAudio beep for critical/high, repeated every 5 min until acked.
- `scripts/e2e.sh` (`cmd/e2e`): own sims on :7077, own farm, all 11 criteria. Fresh `make up` run:

| # | Result |
|---|---|
| 1 | 3 pending 0.3 s after the last sim started |
| 2 | `set_config` acked ≤ 43 ms; names in hub snapshots |
| 3 | override → backend WS 32 ms; compare green |
| 4 | zone → pump → pressure → pair → floats → EC → flush → pump off → zone closed; job done, 116 points |
| 5 | 3 jobs at the same time, 1 shifted by the 2-pump limit, preview warning |
| 6 | pump off 301 ms, critical alarm 107 ms after pressure > 4 bar; latched until reset |
| 7 | 60 s net loss: job done, 109 replayed, 0 duplicate seq, max gap 2.0 s |
| 8 | interrupted, relays off after boot, not restarted |
| 9 | run-now while running → `busy`; close zone while pumping → `pump_running` |
| 10 | hub killed → new hub in 0.03 s |
| 11 | `go test ./...` green; 20 interlock tests |

- The first fresh run failed criterion 2: the backend MQTT client sat on paho's 30 s connect timeout during a cold start. Fixed (5 s), re-run 11/11.
