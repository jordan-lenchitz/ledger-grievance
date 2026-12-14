.PHONY: up down build-cli test lint bench security-scan profile generate \
	ci ci-pull ci-hygiene ci-lint ci-unit ci-integration ci-fuzz ci-bench ci-docker ci-e2e ci-iac ci-security \
	iac-init iac-fmt iac-validate iac-plan iac-apply \
	tofu-init tofu-fmt tofu-validate tofu-plan tofu-apply \
	terraform-init terraform-fmt terraform-validate terraform-plan terraform-apply help

IAC ?= $(shell command -v tofu 2>/dev/null || echo terraform)
IAC_DIR ?= $(shell [ -d tofu ] && echo tofu || echo terraform)

# default target
help:
	@echo "auspicious gopher ledger build system"
	@echo "usage: make <target>"
	@echo ""
	@echo "ci targets (100% docker-backed local parity):"
	@echo "  ci             run the complete tier 1 ci suite locally"
	@echo "  ci-pull        pre-pull all pinned ci docker images"
	@echo "  ci-hygiene     validate go.mod, compose, json, prometheus.yml, workflows"
	@echo "  ci-lint        run golangci-lint (go-app & cli) and hadolint"
	@echo "  ci-unit        build all binaries, run -short -race unit tests + coverage gate"
	@echo "  ci-integration run testcontainers mariadb integration + migration round-trip"
	@echo "  ci-fuzz        run go fuzz targets (override FUZZ_TIME=10s)"
	@echo "  ci-bench       run benchmark smoke checks"
	@echo "  ci-docker      build production go-app docker image"
	@echo "  ci-e2e         run containerized full-stack e2e smoke test + ledger-cli"
	@echo "  ci-iac         run opentofu fmt -check, init, and validate"
	@echo "  ci-security    run govulncheck + trivy (fs, config, image)"
	@echo ""
	@echo "dev targets:"
	@echo "  up             spin up the entire stack using docker compose"
	@echo "  down           tear down the stack"
	@echo "  test           run all tests with fresh results"
	@echo "  lint           run golangci-lint for a clean gopher soul"
	@echo "  bench          benchmark the service layer for performant kindness"
	@echo "  security-scan  run govulncheck to identify known vulnerabilities"
	@echo "  profile        collect a 30s cpu profile from the local service"
	@echo "  generate       run go generate across modules"
	@echo "  build-cli      compile the auspicious cli tool"
	@echo "  iac-init       initialize opentofu or terraform providers for declarative serenity"
	@echo "  iac-fmt        format iac configurations with loving care"
	@echo "  iac-validate   validate iac state intentions for inner peace"
	@echo "  iac-plan       preview infrastructure reconciliation with open hearts"
	@echo "  iac-apply      apply declarative kubernetes and observability state"

ci:
	@./scripts/ci.sh all

ci-pull:
	@./scripts/ci.sh pull

ci-hygiene:
	@./scripts/ci.sh hygiene

ci-lint:
	@./scripts/ci.sh lint

ci-unit:
	@./scripts/ci.sh unit

ci-integration:
	@./scripts/ci.sh integration

ci-fuzz:
	@./scripts/ci.sh fuzz

ci-bench:
	@./scripts/ci.sh bench

ci-docker:
	@./scripts/ci.sh docker

ci-e2e:
	@./scripts/ci.sh e2e

ci-iac:
	@./scripts/ci.sh iac

ci-security:
	@./scripts/ci.sh security

up:
	docker compose up --build

down:
	docker compose down

test:
	cd go-app && go test -v -race -count=1 ./...
	cd cli && go test -v -race -count=1 ./...

lint:
	cd go-app && golangci-lint run --config ../.golangci.yml ./...
	cd cli && golangci-lint run --config ../.golangci.yml ./...

bench:
	cd go-app && go test -bench=. -benchmem -run=^$$ ./...

security-scan:
	cd go-app && govulncheck ./...
	cd cli && govulncheck ./...

profile:
	curl -s http://localhost:8000/debug/pprof/profile?seconds=30 > cpu.prof
	@echo "cpu profile saved to cpu.prof"

generate:
	cd go-app && go generate ./...
	cd cli && go generate ./...

build-cli:
	cd cli && go build -o ../ledger-cli .

iac-init tofu-init terraform-init:
	cd $(IAC_DIR) && $(IAC) init -backend=false

iac-fmt tofu-fmt terraform-fmt:
	cd $(IAC_DIR) && $(IAC) fmt -recursive

iac-validate tofu-validate terraform-validate: iac-init
	cd $(IAC_DIR) && $(IAC) validate

iac-plan tofu-plan terraform-plan:
	cd $(IAC_DIR) && $(IAC) plan

iac-apply tofu-apply terraform-apply:
	cd $(IAC_DIR) && $(IAC) apply
