#!/usr/bin/env bash
# Deploy ferti to one Ubuntu 24.04 host that already runs Caddy and PostgreSQL 17
# (default: ssh alias sinbad). No docker: the server is a systemd unit, the DB is a
# "ferti" database + role in the host's Postgres, EMQX is the native package.
# Builds locally (linux binary + web dist) and copies them to $DIR. Re-run to update.
# First run also: installs TimescaleDB into Postgres 17 (one Postgres restart),
# installs EMQX, writes $DIR/.env with random secrets, creates superadmin "admin".
# Also runs the board demo (board-001) and $SIMS simulators (sim-001..) on the host, their
# pages at $BOARD_DOMAIN / $SIM_DOMAIN behind login demo / DEMO_PASS. Register the devices
# in the web app first; until then they retry. SIM_IDS adds simulators for devices registered
# under other ids (ferti-simdev@ID); they stay enabled and are restarted by later deploys.
# BOARD_IDS does the same with board demos (ferti-boarddev@ID, page at $BOARD_DOMAIN/ID/).
# One id runs one way: naming it in one list stops it in the other.
#   scripts/deploy.sh                      # HOST=sinbad DOMAIN=smartfarm.tinymap.live SIMS=3
#   SIM_IDS="KINCONY-B8" scripts/deploy.sh # also simulate device KINCONY-B8
#   BOARD_IDS="KINCONY-B8" scripts/deploy.sh # or run it as a board demo (same simulator, board page)
set -euo pipefail
HOST=${HOST:-sinbad}
DOMAIN=${DOMAIN:-smartfarm.tinymap.live}
BOARD_DOMAIN=${BOARD_DOMAIN:-board.tinymap.live}
SIM_DOMAIN=${SIM_DOMAIN:-sim.tinymap.live}
SIMS=${SIMS:-3}
SIM_IDS=${SIM_IDS:-}
BOARD_IDS=${BOARD_IDS:-}
[[ "$SIM_IDS $BOARD_IDS" =~ ^[A-Za-z0-9_\ -]*$ ]] || { echo "SIM_IDS/BOARD_IDS: device ids are letters, digits, _ and -" >&2; exit 1; }
DIR=/opt/ferti
cd "$(dirname "$0")/.."

echo "==> build"
for c in server boarddemo simdevice; do
  GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -tags timetzdata -o "bin/$c-linux-amd64" "./cmd/$c"
done
(cd web && npm ci --no-audit --no-fund && npm run build)

echo "==> copy to $HOST:$DIR"
ssh "$HOST" "mkdir -p $DIR/web && chmod 755 $DIR"
for c in server boarddemo simdevice; do rsync -az "bin/$c-linux-amd64" "$HOST:$DIR/$c.new"; done
rsync -az --delete web/dist/ "$HOST:$DIR/web/"
rsync -az deploy/ferti.service deploy/ferti-board.service deploy/ferti-sim@.service deploy/ferti-simdev@.service deploy/ferti-boarddev@.service "$HOST:/etc/systemd/system/"
sed "s/__DOMAIN__/$DOMAIN/" deploy/ferti.caddy | ssh "$HOST" "cat > /etc/caddy/sites/ferti.caddy"
sed "s/__BOARD_DOMAIN__/$BOARD_DOMAIN/; s/__SIM_DOMAIN__/$SIM_DOMAIN/" deploy/ferti-demo.caddy | ssh "$HOST" "cat > $DIR/ferti-demo.caddy"

echo "==> install and start on $HOST"
ssh "$HOST" "DOMAIN=$DOMAIN DIR=$DIR SIMS=$SIMS SIM_IDS='$SIM_IDS' BOARD_IDS='$BOARD_IDS' bash -s" <<'EOF'
set -euo pipefail
cd "$DIR"
pgq() { sudo -u postgres psql -v ON_ERROR_STOP=1 -Atq "$@"; }

if [ ! -f .env ]; then
  r() { openssl rand -hex 16; }
  pg=$(r)
  (umask 077; cat > .env <<ENV
ADMIN_PASS=$(r)
PG_PASS=$pg
DATABASE_URL=postgres://ferti:$pg@127.0.0.1:5432/ferti?sslmode=disable
MQTT_URL=tcp://127.0.0.1:1883
MQTT_PUBLIC_URL=tcp://$DOMAIN:1883
MQTT_SUPERUSER=ferti-backend
MQTT_SUPERPASS=$(r)
EMQX_HOOK_SECRET=$(r)
EMQX_DASHBOARD_PASS=$(r)
SESSION_SECRET=$(r)
FERTI_CLAIM_KEY=$(r)
HTTP_ADDR=127.0.0.1:8180
ALLOWED_ORIGINS=$DOMAIN
ENV
)
fi
grep -q '^DEMO_PASS=' .env || echo "DEMO_PASS=$(openssl rand -hex 8)" >> .env
# Shared Telegram alert bot: paste the @BotFather token here, then restart ferti (empty = off).
grep -q '^TELEGRAM_BOT_TOKEN=' .env || echo 'TELEGRAM_BOT_TOKEN=' >> .env
set -a; . ./.env; set +a

# TimescaleDB must be preloaded: the one time it is added, Postgres restarts (every DB on it, a few seconds).
if [ "$(pgq -c 'show shared_preload_libraries')" != timescaledb ]; then
  cur=$(pgq -c 'show shared_preload_libraries')
  [ -z "$cur" ] || { echo "shared_preload_libraries is '$cur': add timescaledb to it by hand" >&2; exit 1; }
  if ! dpkg -s timescaledb-2-postgresql-17 >/dev/null 2>&1; then
    curl -fsSL https://packagecloud.io/timescale/timescaledb/gpgkey | gpg --dearmor --yes -o /usr/share/keyrings/timescaledb.gpg
    echo "deb [signed-by=/usr/share/keyrings/timescaledb.gpg] https://packagecloud.io/timescale/timescaledb/ubuntu/ noble main" \
      > /etc/apt/sources.list.d/timescaledb.list
    apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends timescaledb-2-postgresql-17
  fi
  printf "shared_preload_libraries = 'timescaledb'\ntimescaledb.telemetry_level = off\n" \
    > /etc/postgresql/17/main/conf.d/timescaledb.conf
  systemctl restart postgresql@17-main
fi
pgq -c "select 1 from pg_roles where rolname = 'ferti'" | grep -q 1 || pgq -c "create role ferti login password '$PG_PASS'"
pgq -c "select 1 from pg_database where datname = 'ferti'" | grep -q 1 || pgq -c "create database ferti owner ferti"
pgq -d ferti -c "create extension if not exists timescaledb" # superuser only; the migration's own create is then a no-op

emqx_new=
if ! dpkg -s emqx >/dev/null 2>&1; then
  curl -fsSLo /tmp/emqx.deb https://packages.emqx.io/emqx-ce/v5.8.6/emqx-5.8.6-ubuntu24.04-amd64.deb
  DEBIAN_FRONTEND=noninteractive apt-get install -y -qq /tmp/emqx.deb && rm -f /tmp/emqx.deb
  mkdir -p /etc/systemd/system/emqx.service.d
  printf '[Service]\nMemoryMax=512M\n' > /etc/systemd/system/emqx.service.d/ferti.conf
fi
if ! grep -q '^# ferti' /etc/emqx/emqx.conf; then
  emqx_new=1
  cat >> /etc/emqx/emqx.conf <<CONF

# ferti: device auth and ACL through the backend's HTTP hooks (written by scripts/deploy.sh)
authentication = [{
  mechanism = password_based, backend = http, enable = true, method = post
  url = "http://127.0.0.1:8180/internal/emqx/auth"
  headers {"content-type" = "application/json", "x-ferti-hook-secret" = "$EMQX_HOOK_SECRET"}
  body {username = "\${username}", password = "\${password}", clientid = "\${clientid}"}
}]
authorization {
  no_match = deny
  sources = [{
    type = http, enable = true, method = post
    url = "http://127.0.0.1:8180/internal/emqx/acl"
    headers {"content-type" = "application/json", "x-ferti-hook-secret" = "$EMQX_HOOK_SECRET"}
    body {username = "\${username}", clientid = "\${clientid}", topic = "\${topic}", action = "\${action}"}
  }]
}
dashboard.listeners.http.bind = "127.0.0.1:18083"
CONF
fi

id ferti >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin ferti
for c in server boarddemo simdevice; do mv "$c.new" "$c"; done
systemctl daemon-reload
systemctl enable --quiet ferti emqx
systemctl restart ferti
for _ in $(seq 30); do curl -fs 127.0.0.1:8180/healthz >/dev/null && break; sleep 1; done
curl -fs 127.0.0.1:8180/healthz >/dev/null || { journalctl -u ferti -n 30 --no-pager; exit 1; }

# EMQX after the server: it marks the auth hook down if unreachable when it starts.
if [ -n "$emqx_new" ]; then
  systemctl restart emqx
  for _ in $(seq 60); do emqx ctl status >/dev/null 2>&1 && break; sleep 1; done
  # "started" comes before the admin table is ready: retry.
  ok=; for _ in $(seq 30); do emqx ctl admins passwd admin "$EMQX_DASHBOARD_PASS" >/dev/null 2>&1 && { ok=1; break; }; sleep 1; done
  [ -n "$ok" ] || echo "WARN: EMQX dashboard password not changed (still the default)" >&2
fi
pgq -d ferti -c "select 1 from users where role = 'superadmin'" | grep -q 1 ||
  printf '%s\n' "$ADMIN_PASS" | ./server setuser -username admin

# One device id runs one way: a board demo stops its simulator and vice versa.
for id in $BOARD_IDS; do systemctl disable --now --quiet "ferti-simdev@$id" 2>/dev/null || true; done
for id in $SIM_IDS; do systemctl disable --now --quiet "ferti-boarddev@$id" 2>/dev/null || true; rm -f "boards/$id.env"; done
sims=$(seq -f 'ferti-sim@%g' 1 "$SIMS")
# Named simulators: the ones already running (so they get the new binary) plus SIM_IDS.
sims="$sims $(systemctl list-units --plain --no-legend 'ferti-simdev@*' | awk '{print $1}')"
for id in $SIM_IDS; do sims="$sims ferti-simdev@$id"; done
# Board demos for other ids: a stable port each in boards/ID.env, a page at BOARD_DOMAIN/ID/.
mkdir -p boards
for id in $BOARD_IDS; do
  [ -f "boards/$id.env" ] && continue
  last=$( (sed -n 's/^PORT=//p' boards/*.env 2>/dev/null || true) | sort -n | tail -1)
  echo "PORT=$(( ${last:-7008} + 1 ))" > "boards/$id.env"
done
echo "# board demos for other device ids, written by scripts/deploy.sh" > boards.caddy
for f in boards/*.env; do
  [ -e "$f" ] || continue
  id=$(basename "$f" .env); port=$(sed -n 's/^PORT=//p' "$f")
  printf 'redir /%s /%s/\nhandle_path /%s/* {\n\treverse_proxy 127.0.0.1:%s\n}\n' "$id" "$id" "$id" "$port" >> boards.caddy
  sims="$sims ferti-boarddev@$id"
done
systemctl enable --quiet ferti-board $sims
systemctl restart ferti-board $sims

ufw allow 1883/tcp >/dev/null
hash=$(caddy hash-password --plaintext "$DEMO_PASS")
sed "s|__DEMO_HASH__|$hash|" ferti-demo.caddy > /etc/caddy/sites/ferti-demo.caddy && rm ferti-demo.caddy
# A broken site file would also break the host's other sites on their next reload.
caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile >/dev/null 2>&1 ||
  { rm -f /etc/caddy/sites/ferti.caddy /etc/caddy/sites/ferti-demo.caddy; exit 1; }
systemctl reload caddy
systemctl is-active ferti emqx ferti-board $sims
EOF

echo "==> check https://$DOMAIN"
# The first time, Caddy gets the certificate after the reload: give it a minute.
for _ in $(seq 30); do curl -fs -o /dev/null "https://$DOMAIN/" && break; sleep 2; done
curl -fsS -o /dev/null -w "web %{http_code}\n" "https://$DOMAIN/"
echo "done. passwords (superadmin admin, demo pages demo): ssh $HOST grep -E '^(ADMIN|DEMO)_PASS' $DIR/.env"
