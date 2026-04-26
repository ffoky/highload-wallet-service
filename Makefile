COVERAGE_FILE ?= coverage.out

.PHONY: build test fmt vet lint format gen up down loadtest config

build:
	mkdir -p bin
	go build -o ./bin/wallet ./cmd/wallet

test:
	go test --race -count=1 -coverprofile='$(COVERAGE_FILE)' ./...
	go tool cover -func='$(COVERAGE_FILE)' | grep ^total | tr -s '\t'

fmt:
	go fmt ./...

vet:
	go vet ./...

lint:
	golangci-lint run -j8 --fix

format: fmt vet lint

gen:
	go generate ./...
	go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen \
		-config api/wallet.cfg.yaml api/wallet-api.yaml

up:
	docker compose up --build

down:
	docker compose down -v


loadtest:
	go test -tags=load -v -timeout 15m ./loadtest/...

config:
	cp .env.example config.env
