# CryptoCard API — developer tasks
# Requires: go 1.23+, docker, golang-migrate CLI (or use the dockerised `migrate` service).

SHELL       := /bin/sh
BINARY      := bin/api
PKG         := ./...
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT      ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
BUILD_TIME  ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS     := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildTime=$(BUILD_TIME)

DB_URL ?= postgres://cryptocard:cryptocard_dev_password@localhost:5432/cryptocard?sslmode=disable

.DEFAULT_GOAL := help

## help: list available targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## tidy: sync go.mod / go.sum
tidy:
	go mod tidy

## build: compile the API binary into ./bin
build:
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/api

## run: run the API against the local .env
run:
	go run ./cmd/api

## test: run the full test suite with race detector and coverage
test:
	go test -race -covermode=atomic -coverprofile=coverage.out $(PKG)

## cover: open the HTML coverage report
cover: test
	go tool cover -html=coverage.out

## lint: static analysis (vet + golangci-lint when installed)
lint:
	go vet $(PKG)
	@command -v golangci-lint >/dev/null 2>&1 && golangci-lint run || echo "golangci-lint not installed, ran go vet only"

## fmt: format all Go source
fmt:
	gofmt -s -w .

## migrate-up: apply all pending migrations
migrate-up:
	migrate -path migrations -database "$(DB_URL)" up

## migrate-down: roll back the most recent migration
migrate-down:
	migrate -path migrations -database "$(DB_URL)" down 1

## migrate-new: scaffold a migration pair, e.g. make migrate-new name=add_cards
migrate-new:
	@test -n "$(name)" || (echo "usage: make migrate-new name=<snake_case_name>" && exit 1)
	migrate create -ext sql -dir migrations -seq $(name)

## migrate-force: reset a dirty migration state, e.g. make migrate-force version=3
migrate-force:
	@test -n "$(version)" || (echo "usage: make migrate-force version=<n>" && exit 1)
	migrate -path migrations -database "$(DB_URL)" force $(version)

## up: start the whole stack (postgres, redis, migrations, api)
up:
	docker compose -f ../docker-compose.yml up -d --build

## down: stop the stack, keep volumes
down:
	docker compose -f ../docker-compose.yml down

## nuke: stop the stack and delete all data volumes
nuke:
	docker compose -f ../docker-compose.yml down -v

## logs: tail API logs
logs:
	docker compose -f ../docker-compose.yml logs -f api

.PHONY: help tidy build run test cover lint fmt migrate-up migrate-down migrate-new migrate-force up down nuke logs
