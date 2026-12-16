SHELL := /bin/bash
COMPOSE ?= docker-compose
N ?= 3
ID ?= sim-001

-include .env
export

.PHONY: env up infra down migrate server superadmin web build-sim sim sims board test e2e seed sqlc logs deploy

env:
	@test -f .env || cp .env.example .env

up: env ## full stack: emqx, timescaledb, server, web
	$(COMPOSE) up -d --build --wait

infra: env ## only emqx + db; EMQX hooks point at `make server` on the host
	EMQX_HOOK_BASE=http://host.docker.internal:8080 $(COMPOSE) up -d --no-deps --wait emqx timescaledb

down:
	$(COMPOSE) down

migrate:
	goose -dir migrations postgres "$(DATABASE_URL)" up

server:
	go run ./cmd/server

superadmin: ## create or reset superadmin ADMIN_USER/ADMIN_PASS (after the server has migrated the DB)
	@printf '%s\n' "$(ADMIN_PASS)" | go run ./cmd/server setuser -username "$(ADMIN_USER)"

web:
	cd web && npm install && npm run dev

build-sim:
	go build -o bin/simdevice ./cmd/simdevice

sim: build-sim
	./bin/simdevice -id $(ID)

sims: build-sim
	scripts/run-sims.sh $(N)

BOARD ?= board-001
board: ## simulated device shown as its boards (register $(BOARD) first); page at http://127.0.0.1:7008
	go run ./cmd/boarddemo -id $(BOARD)

test:
	go test ./...

deploy: ## build locally, ship to HOST (sinbad) and run behind its Caddy at DOMAIN
	scripts/deploy.sh

e2e:
	scripts/e2e.sh

seed:
	$(COMPOSE) exec -T timescaledb psql -U ferti -d ferti -v ON_ERROR_STOP=1 < scripts/seed.sql

sqlc:
	sqlc generate

logs:
	$(COMPOSE) logs -f --tail=100
