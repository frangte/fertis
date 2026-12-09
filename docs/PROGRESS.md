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

## M4 – Hub + 3D UI — mostly done (Wave 1, agents D, E); scenarios remain (Wave 2)
- Hub/peer with election (takeover 1.05–1.47 s), REST + /ws per docs/hub-protocol.md, 3D scene, annotations, popovers, fault panel, connection/MQTT-log/compare panels.

## Gate 1 — realtime slice verified 2026-12-09 on `make up` (full compose)
- Criterion 1: `make sims N=3` → 3 devices pending after **1.2 s**.
- Criterion 2: assign → `set_config` ack RTT **8–11 ms**; device holds the new names ~0.2 s after assign; 3D UI shows "Nhà A1-1…5".
- Criterion 3: hub pressure override on a peer sim → telemetry pushed to a backend WS client in **33–54 ms**; compare panel green (lag ~128 ms, ~100 ms of it Docker-VM vs host clock offset); management UI sparkline follows.
- `go test ./...` green (12 packages with tests); web `npm run build` + vitest green.
