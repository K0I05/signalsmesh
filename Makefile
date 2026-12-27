VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/K0I05/signalsmesh/internal/api.Version=$(VERSION)

.PHONY: all web build test db run up down

all: web build

web:
	cd web && npm ci && npm run build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/signalsmesh ./cmd/signalsmesh
	go build -o bin/smctl ./cmd/smctl

test:
	go vet ./...
	go test ./...

db:
	docker compose -f deploy/docker-compose.dev.yml up -d db

run: build
	@if [ -f deploy/.env ]; then set -a; . ./deploy/.env; set +a; fi; \
	export SIGNALSMESH_DATABASE_URL="$${SIGNALSMESH_DATABASE_URL:-postgres://signalsmesh:$${POSTGRES_PASSWORD:-signalsmesh}@localhost:5432/signalsmesh?sslmode=disable}"; \
	exec ./bin/signalsmesh

up:
	sh deploy/init-env.sh
	docker compose -f deploy/docker-compose.yml up --build

down:
	docker compose -f deploy/docker-compose.yml down
