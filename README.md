# Ferti — greenhouse fertigation IoT platform (phase 1)

MQTT broker (EMQX), Go backend, React management UI, and `simdevice`: a faithful simulator of one fertigation cluster (KinCony B8 + E8v3 controller, rig physics, firmware logic) with a shared 3D UI.

## Demo from a blank machine (5 commands)

Requires Docker with Compose, Go ≥ 1.22 and `make`. Node is not needed for the demo; the web UI runs in a container.

```bash
make up            # emqx + timescaledb + server + web (copies .env.example → .env; first build takes a few minutes)
make superadmin    # superadmin ADMIN_USER/ADMIN_PASS from .env into the users table (also resets its password)
make seed          # sample farm "Trang trại mẫu" + 3 recipes + product "Ferti Doser B8+E8 v3"
open http://localhost:5173          # login admin / admin123 → "Quản trị" → "Thiết bị" → register sim-001..003 into "Trang trại mẫu"
make sims N=3      # simulators sim-001..003 (unregistered ids are refused at hello); 3D hub UI at http://127.0.0.1:7007
scripts/e2e.sh     # optional: acceptance test of every criterion (~6 min, uses its own sims on :7077)
```

Then, in the management UI, open a cluster → **Chạy ngay** with recipe "Thử nhanh (demo)" and watch the 3D rig run the job.
In the 3D UI, click any label to override a value or inject a fault, or run a prebuilt scenario.

### Board-only demo (simpler)

To show just the controller board without the full irrigation rig: register `board-001` under "Quản trị" → "Thiết bị", run `make board`, and open http://127.0.0.1:7008 next to that cluster's page in the management UI. Every relay, DI, and sensor slider on the board page is sent as real telemetry (board → EMQX → server → WS), so the cluster page updates live. The board runs no jobs, so it refuses **Chạy ngay**.

`docker compose` (the plugin) works too: `make up COMPOSE="docker compose"`.

## Ports

| | Port |
|---|---|
| MQTT / EMQX dashboard | 1883 / 18083 |
| PostgreSQL + TimescaleDB | 5432 |
| Backend REST + WS | 8080 |
| Management UI (Vite dev) | 5173 |
| Simulator hub UI | 7007 |

## Make targets

`up`, `down`, `infra` (only emqx + db, with hooks pointed at a server on the host), `server` (backend on the host), `web` (Vite on the host), `migrate`, `seed`, `build-sim`, `sim ID=...`, `sims N=3`, `test`, `e2e`, `sqlc`, `logs`, `deploy` (`scripts/deploy.sh`: builds locally, runs it on `HOST`, default `sinbad`, with systemd, the host's Postgres 17 + TimescaleDB and native EMQX, behind its Caddy at `DOMAIN`, default `smartfarm.tinymap.live`).

Backend development loop: `make infra && make server`, plus `make web` in another terminal.

## Repository layout

| Path | What |
|---|---|
| `pkg/protocol` | MQTT contract (topics, payloads), the single source of truth |
| `cmd/server`, `internal/server/*` | backend: `emqxhook`, `provision`, `ingest`, `live`, `ws`, `command`, `scheduler`, `alert`, `api`, `store` (sqlc) |
| `cmd/boarddemo` | one simulated device (same firmware + rig as `simdevice`) shown as its B8/E8 boards, page on 127.0.0.1:7008 |
| `cmd/simdevice`, `internal/sim/*` | simulator: `plant` (physics), `hal` + `halsim` (B8/E8v3/RS485), `fw` (firmware), `scenario`, `device` (runtime), `hub` (7007 hub/peer), `web` (3D UI, embedded) |
| `web/` | management UI (React 18 + Vite) |
| `migrations/` | goose migrations (applied by the server at startup) |
| `cmd/e2e`, `scripts/` | acceptance test, sim runner, seed |
| `docs/` | `SPEC.md` (requirements), `mqtt-protocol.md`, `api.md`, `hub-protocol.md`, `DECISIONS.md`, `PROGRESS.md` |

## Tests

```bash
go test ./...                 # unit + headless firmware/physics tests (DB tests run when DATABASE_URL is reachable)
cd web && npm test            # vitest
scripts/e2e.sh                # acceptance criteria against the running stack
```

Every interlock in the firmware has its own test: `go test -run TestInterlock_ -v ./internal/sim/fw/`.
