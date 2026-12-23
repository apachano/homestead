.PHONY: help dev build test lint type-check pre-commit dev-logs deploy install install-debian clean uat-up uat-status uat-down

VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -X homestead/internal/buildinfo.Version=$(VERSION) -X homestead/internal/buildinfo.Commit=$(COMMIT) -X homestead/internal/buildinfo.BuildTime=$(BUILD_TIME)

help:
	@echo "make dev          Start backend and frontend development servers"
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
	@$(MAKE) -j2 dev-backend dev-frontend

dev-backend:
	cd backend && HOMESTEAD_API_ADDR=127.0.0.1:8080 HOMESTEAD_PROXY_ADDR=127.0.0.1:8081 HOMESTEAD_MARKETPLACE_FILE=../marketplace/catalog.json go run ./cmd/homestead-manager

dev-frontend:
	cd frontend && npm run dev

build:
	cd frontend && npm install && npm run build
	rm -rf backend/internal/api/static/*
	cp -R frontend/dist/. backend/internal/api/static/
	cd backend && go mod tidy && go build -ldflags "$(LDFLAGS)" -o ../homestead-manager ./cmd/homestead-manager
	cd backend && go build -ldflags "$(LDFLAGS)" -o ../homestead-updater ./cmd/homestead-updater

test:
	cd backend && go test -race ./...
	cd frontend && npm test -- --run

lint:
	cd backend && gofmt -w $$(find . -name '*.go' -not -path './vendor/*') && go vet ./...
	cd frontend && npm run lint

type-check:
	cd frontend && npm run type-check

pre-commit: type-check lint test

dev-logs:
	docker compose -f dev/docker-compose.proxy.yml logs -f

deploy:
	docker compose up -d docker-socket-proxy

uat-up:
	bash scripts/uat.sh up

uat-status:
	bash scripts/uat.sh status

uat-down:
	bash scripts/uat.sh down

install: build
	sudo id homestead >/dev/null 2>&1 || sudo useradd --system --home-dir /var/lib/homestead --shell /usr/sbin/nologin homestead
	docker compose up -d docker-socket-proxy
	sudo install -d -m 0755 /opt/homestead
	sudo install -d -m 0755 /etc/homestead
	sudo install -d -o homestead -g homestead -m 0700 /var/lib/homestead
	sudo install -m 0755 homestead-manager /opt/homestead/homestead-manager
	sudo install -m 0644 dev/docker-compose.proxy.yml /opt/homestead/docker-compose.proxy.yml
	@if ! sudo test -e /etc/homestead/marketplace.json; then \
		sudo install -m 0644 marketplace/catalog.json /etc/homestead/marketplace.json; \
	else \
		echo "Preserving existing /etc/homestead/marketplace.json"; \
	fi
	sudo install -m 0644 deploy/homestead-manager.service /etc/systemd/system/homestead-manager.service
	sudo systemctl daemon-reload
	sudo systemctl enable --now homestead-manager

install-debian: build
	bash scripts/install-debian.sh

clean:
	rm -rf frontend/node_modules frontend/dist backend/internal/api/static/* homestead-manager homestead-updater
