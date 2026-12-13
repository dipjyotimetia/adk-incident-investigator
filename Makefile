export PATH := /usr/local/go/bin:$(PATH)

.PHONY: test lint vet build up otel-demo eval ui web smoke-live ci-up scenario scenarios

test:
	go test -race ./...

vet:
	go vet ./...

lint:
	golangci-lint run ./...

build:
	go build -o bin/investigator ./cmd/investigator
	go build -o bin/payments ./cmd/payments
	go build -o bin/mcp ./cmd/mcp
	go build -o bin/approve ./cmd/approve
	go build -o bin/eval ./cmd/eval
	go build -o bin/fraud ./cmd/fraud
	go build -o bin/dispute ./cmd/dispute
	go build -o bin/scheduler ./cmd/scheduler
	go build -o bin/smoke ./cmd/smoke
	go build -o bin/adkweb ./cmd/adkweb
	go build -o bin/scenarios ./cmd/scenarios

eval:
	go run ./cmd/eval -mode mock

# List demo scenarios (no stack required).
scenarios:
	@go run ./cmd/scenarios

# Seed one scenario and wake the investigator. Example:
#   DEMO_INJECT=1 make scenario SCENARIO=pool-exhaustion
SCENARIO ?= pool-exhaustion
scenario:
	DEMO_INJECT=$${DEMO_INJECT:-1} ./scripts/demo.sh $(SCENARIO)

up:
	docker compose --env-file .env.example -f deploy/compose/docker-compose.yml up --build

otel-demo:
	test -d .cache/opentelemetry-demo || git clone --depth 1 --branch 3.2.0 https://github.com/open-telemetry/opentelemetry-demo.git .cache/opentelemetry-demo
	docker compose -f .cache/opentelemetry-demo/docker-compose.yml -f deploy/otel-demo/override.yml up --build

ui:
	cd web && npm start

# ADK web UI for all three agents. Mock model unless ANTHROPIC_API_KEY is set.
# Open http://127.0.0.1:8088/ui/
web:
	STUB_FAULT=$${STUB_FAULT:-poisonMessage} go run ./cmd/adkweb

# One live Claude investigation, one fraud proposal, and one dispute.
# Refuses to run when ANTHROPIC_API_KEY is unset. The key is not printed.
smoke-live:
	@if [ -z "$$ANTHROPIC_API_KEY" ]; then echo "ANTHROPIC_API_KEY is not set; live smoke was not sent"; exit 2; fi
	go run ./cmd/smoke

ci-up:
	docker compose -f deploy/compose/ci.yml up --build -d
	bash scripts/ci-mock-flow.sh
