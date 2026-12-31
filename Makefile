.PHONY: help dev dev-uat build test lint type-check pre-commit dev-logs deploy install install-debian clean uat-up uat-status uat-down

VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X homestead/internal/buildinfo.Version=$(VERSION) -X homestead/internal/buildinfo.Commit=$(COMMIT) -X homestead/internal/buildinfo.BuildTime=$(BUILD_TIME)

help:
	@echo "make dev          Start backend and frontend development servers"
	@echo "make dev-uat      Start dev servers using dev/uat/catalog.json for Marketplace upgrade UAT"
	@echo "make build        Build frontend and Go binary"
	@echo "make test         Run Go and frontend tests"
	@echo "make lint         Run Go and frontend linters"
	@echo "make type-check   Run frontend TypeScript checks"
	@echo "make pre-commit   Run formatting, type-check, and tests"
	@echo "make deploy       Start the loopback Docker socket proxy"
	@echo "make uat-up       Start named Homestead and foreign UAT containers"
	@echo "make uat-status   Show the UAT containers in Homestead's inventory"
	@echo "make uat-down     Stop and remove the named UAT containers"
	@echo "make install      Install the native binary and systemd service"
	@echo "make install-debian Install versioned releases layout and homestead-updater"
	@echo "make dev-logs     Tail development Docker logs"

dev:
	@mkdir -p backend/internal/api/static
	@test -f backend/internal/api/static/placeholder.txt || : > backend/internal/api/static/placeholder.txt
	@$(MAKE) -j2 dev-backend dev-frontend

dev-backend:
	cd backend && HOMESTEAD_API_ADDR=127.0.0.1:8080 HOMESTEAD_PROXY_ADDR=127.0.0.1:8081 HOMESTEAD_LOCAL_SUFFIX=-dev HOMESTEAD_MARKETPLACE_FILE=../marketplace/catalog.json go run ./cmd/homestead-manager

dev-uat:
	@mkdir -p backend/internal/api/static
	@test -f backend/internal/api/static/placeholder.txt || : > backend/internal/api/static/placeholder.txt
	@$(MAKE) -j2 dev-uat-backend dev-frontend

dev-uat-backend:
	cd backend && HOMESTEAD_API_ADDR=127.0.0.1:8080 HOMESTEAD_PROXY_ADDR=127.0.0.1:8081 HOMESTEAD_LOCAL_SUFFIX=-dev HOMESTEAD_MARKETPLACE_FILE=../dev/uat/catalog.json go run ./cmd/homestead-manager

dev-frontend:
	cd frontend && npm run dev

build:
	cd frontend && npm ci && npm run build
	rm -rf backend/internal/api/static/*
	mkdir -p backend/internal/api/static
	cp -R frontend/dist/. backend/internal/api/static/
	cd backend && CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o ../homestead-manager ./cmd/homestead-manager
	cd backend && CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o ../homestead-updater ./cmd/homestead-updater

test:
	cd backend && go test -race ./...
	cd frontend && npm test -- --run

lint:
	@unformatted="$$(gofmt -l backend)"; \
	if [ -n "$$unformatted" ]; then \
		echo "Unformatted Go files (run gofmt -w):" >&2; \
		echo "$$unformatted" >&2; \
		exit 1; \
	fi
	cd backend && go vet ./...
	cd frontend && npm run lint

type-check:
	cd frontend && npm run type-check

pre-commit: type-check lint test

dev-logs:
	docker compose logs -f docker-socket-proxy

deploy:
	docker compose up -d docker-socket-proxy

uat-up:
	bash scripts/uat.sh up

uat-status:
	bash scripts/uat.sh status

uat-down:
	bash scripts/uat.sh down

install: install-debian

install-debian: build
	bash scripts/install-debian.sh

clean:
	rm -rf frontend/node_modules frontend/dist backend/internal/api/static/* homestead-manager homestead-updater
