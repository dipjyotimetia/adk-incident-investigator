export PATH := /usr/local/go/bin:$(PATH)

.PHONY: test build up otel-demo eval ui

test:
	go test ./...

build:
	go build -o bin/investigator ./cmd/investigator
	go build -o bin/payments ./cmd/payments
	go build -o bin/mcp ./cmd/mcp
	go build -o bin/approve ./cmd/approve
	go build -o bin/eval ./cmd/eval
	go build -o bin/fraud ./cmd/fraud
	go build -o bin/dispute ./cmd/dispute

eval:
	go run ./cmd/eval -mode mock

up:
	docker compose --env-file .env.example -f deploy/compose/docker-compose.yml up --build

otel-demo:
	test -d .cache/opentelemetry-demo || git clone --depth 1 --branch 3.2.0 https://github.com/open-telemetry/opentelemetry-demo.git .cache/opentelemetry-demo
	docker compose -f .cache/opentelemetry-demo/docker-compose.yml -f deploy/otel-demo/override.yml up --build

ui:
	cd web && npm start
