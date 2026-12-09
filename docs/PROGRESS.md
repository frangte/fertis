# Progress

## M1 – Foundation (Wave 0) — done 2026-12-09
- Repo, `go.mod` (all backend/sim deps pinned), docker-compose (EMQX 5.8.6 with HTTP authn/authz, TimescaleDB pg16, server, web), Makefile, `.env.example`.
- Migrations: full schema (§9.2) + hypertable, 90-day retention, `telemetry_1m` continuous aggregate (2 years). Up/down verified.
- `pkg/protocol`: every topic/payload, decoded against the §7 examples in tests.
- Contracts frozen: `docs/mqtt-protocol.md`, `docs/api.md`, `docs/hub-protocol.md`, `internal/sim/hal` (IO + fw ports), `internal/sim/simapi` (snapshot/fault/scenario names), API stubs for `plant`, `halsim`, `fw`.
- Verified by hand: EMQX → HTTP hook auth (allow, deny, superuser), ACL (own topic only, RC 135 otherwise), shared subscription, `host.docker.internal` under colima.
