VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -X github.com/K0I05/thingsvue/internal/api.Version=$(VERSION)

.PHONY: all web build test db run up down

all: web build

web:
	cd web && npm ci && npm run build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/thingsvue ./cmd/thingsvue

test:
	go vet ./...
	go test ./...

db:
	docker compose -f deploy/docker-compose.yml up -d db

run: build
	./bin/thingsvue

up:
	docker compose -f deploy/docker-compose.yml up --build

down:
	docker compose -f deploy/docker-compose.yml down
