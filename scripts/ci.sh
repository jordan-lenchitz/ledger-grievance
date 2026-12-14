#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

# Pinned container images for 100% local <-> CI parity.
GOLANG_IMAGE="${GOLANG_IMAGE:-golang:1.27.5-alpine}"
GOLANGCI_LINT_IMAGE="${GOLANGCI_LINT_IMAGE:-golangci/golangci-lint:latest-alpine}"
HADOLINT_IMAGE="${HADOLINT_IMAGE:-ghcr.io/hadolint/hadolint:v2.12.0-alpine}"
TRIVY_IMAGE="${TRIVY_IMAGE:-ghcr.io/aquasecurity/trivy:latest}"
OPENTOFU_IMAGE="${OPENTOFU_IMAGE:-ghcr.io/opentofu/opentofu:1.9.0}"
PROMETHEUS_IMAGE="${PROMETHEUS_IMAGE:-prom/prometheus:v2.53.0}"
ACTIONLINT_IMAGE="${ACTIONLINT_IMAGE:-rhysd/actionlint:latest}"
MARIADB_IMAGE="${MARIADB_IMAGE:-mariadb:11.4}"

# Unit coverage floor for go-app/internal/... (override via COVERAGE_MIN=90).
COVERAGE_MIN="${COVERAGE_MIN:-90}"
FUZZ_TIME="${FUZZ_TIME:-10s}"
TRIVY_SEVERITY="${TRIVY_SEVERITY:-HIGH,CRITICAL}"
CI_IMAGE_TAG="${CI_IMAGE_TAG:-ledger-grievance-api:ci}"

# Ensure trivy cache persists across runs for speed.
TRIVY_CACHE_DIR="${TRIVY_CACHE_DIR:-/tmp/ledger-grievance-trivy-cache}"
mkdir -p "$TRIVY_CACHE_DIR"

log()  { printf "\n\033[1;34m==> %s\033[0m\n" "$*"; }
pass() { printf "\033[1;32m[PASS]\033[0m %s\n" "$*"; }
fail() { printf "\033[1;31m[FAIL]\033[0m %s\n" "$*"; }

require_docker() {
  if ! docker info >/dev/null 2>&1; then
    fail "Docker daemon is not reachable. Start Docker before running containerized CI checks."
    exit 1
  fi
}

cmd_pull() {
  require_docker
  log "Pulling pinned CI Docker images"
  for img in \
    "$GOLANG_IMAGE" \
    "$GOLANGCI_LINT_IMAGE" \
    "$HADOLINT_IMAGE" \
    "$TRIVY_IMAGE" \
    "$OPENTOFU_IMAGE" \
    "$PROMETHEUS_IMAGE" \
    "$ACTIONLINT_IMAGE" \
    "$MARIADB_IMAGE"; do
    echo "Pulling $img..."
    docker pull "$img"
  done
  pass "All CI images pulled"
}

cmd_hygiene() {
  require_docker
  log "Hygiene & config contract checks"

  echo "--- Checking Go module/workspace tidiness ---"
  (cd "$ROOT_DIR/go-app" && go mod verify)
  (cd "$ROOT_DIR/cli" && go mod verify)

  echo "--- Checking docker-compose files ---"
  docker compose -f "$ROOT_DIR/docker-compose.yml" config --quiet
  docker compose -f "$ROOT_DIR/docker-compose.ci.yml" config --quiet

  echo "--- Checking JSON assets (Grafana dashboard & OpenAPI spec) ---"
  for jf in "$ROOT_DIR/tofu/dashboards/wholesome.json" "$ROOT_DIR/go-app/docs/swagger.json"; do
    python3 -m json.tool "$jf" >/dev/null
    echo "Valid JSON: $jf"
  done

  echo "--- Checking monitoring/prometheus.yml with promtool ---"
  docker run --rm --entrypoint promtool \
    -v "$ROOT_DIR/monitoring:/etc/prometheus:ro" \
    "$PROMETHEUS_IMAGE" check config /etc/prometheus/prometheus.yml

  echo "--- Checking .github/workflows with actionlint ---"
  docker run --rm \
    -v "$ROOT_DIR:/repo:ro" \
    -w /repo \
    "$ACTIONLINT_IMAGE" -color

  pass "Hygiene & config contracts passed"
}

cmd_lint() {
  require_docker
  log "Linting Go modules (golangci-lint) and Dockerfile (hadolint)"

  local go_mod_cache
  go_mod_cache="$(go env GOMODCACHE 2>/dev/null || echo /tmp/go-mod-cache)"
  mkdir -p "$go_mod_cache" /tmp/golangci-lint-cache /tmp/golangci-go-build-cache

  for mod in go-app cli; do
    echo "--- golangci-lint ($mod) ---"
    docker run --rm \
      -v "$ROOT_DIR:/workspace" \
      -v "$go_mod_cache:/go/pkg/mod" \
      -v "/tmp/golangci-lint-cache:/root/.cache/golangci-lint" \
      -v "/tmp/golangci-go-build-cache:/root/.cache/go-build" \
      -w "/workspace/$mod" \
      "$GOLANGCI_LINT_IMAGE" \
      golangci-lint run --config /workspace/.golangci.yml ./...
  done

  echo "--- hadolint (go-app/Dockerfile) ---"
  docker run --rm -i "$HADOLINT_IMAGE" < "$ROOT_DIR/go-app/Dockerfile"

  pass "Linting passed"
}

cmd_unit() {
  log "Building all binaries and running unit tests (-short -race) + coverage gate"

  echo "--- Building go-app/cmd/server, go-app/cmd/migrate, and cli ---"
  (cd "$ROOT_DIR/go-app" && go build -o /dev/null ./cmd/server && go build -o /dev/null ./cmd/migrate)
  (cd "$ROOT_DIR/cli" && go build -o /dev/null .)

  echo "--- Unit tests (go-app) with coverage ---"
  local cov_file="/tmp/ledger-grievance-coverage.out"
  (cd "$ROOT_DIR/go-app" && go test -short -race -count=1 -covermode=atomic -coverprofile="$cov_file" ./internal/...)
  (cd "$ROOT_DIR/go-app" && go test -short -race -count=1 ./cmd/...)

  local total_cov
  total_cov="$(cd "$ROOT_DIR/go-app" && go tool cover -func="$cov_file" | awk '/^total:/ {gsub("%", "", $3); print $3}')"
  echo "go-app/internal/... total coverage: ${total_cov}% (minimum: ${COVERAGE_MIN}%)"
  awk -v cov="$total_cov" -v min="$COVERAGE_MIN" 'BEGIN { if (cov + 0 < min + 0) exit 1 }' || {
    fail "Coverage ${total_cov}% is below minimum ${COVERAGE_MIN}%"
    exit 1
  }

  echo "--- Unit tests (cli) ---"
  (cd "$ROOT_DIR/cli" && go test -short -race -count=1 -cover ./...)

  pass "Builds, unit tests, and coverage gate (${total_cov}% >= ${COVERAGE_MIN}%) passed"
}

cmd_integration() {
  require_docker
  log "Running Testcontainers integration & migration round-trip tests (MariaDB 11.4)"
  (cd "$ROOT_DIR/go-app" && go test -race -count=1 -v -run 'TestMySQLIncidentRepository_Integration' ./internal/repository/...)
  pass "Integration & migration tests passed"
}

cmd_fuzz() {
  log "Running fuzz tests (${FUZZ_TIME} per target)"
  (cd "$ROOT_DIR/go-app" && go test -fuzz='^FuzzListIncidentsQuery$' -fuzztime="$FUZZ_TIME" ./internal/handler)
  (cd "$ROOT_DIR/go-app" && go test -fuzz='^FuzzMaliciousComplianceMiddleware$' -fuzztime="$FUZZ_TIME" ./internal/handler)
  pass "Fuzz tests passed"
}

cmd_bench() {
  log "Running benchmark smoke suite"
  (cd "$ROOT_DIR/go-app" && go test -bench=. -benchmem -benchtime=50ms -run='^$' ./...)
  pass "Benchmark smoke suite passed"
}

cmd_docker() {
  require_docker
  log "Building production Docker image (${CI_IMAGE_TAG})"
  docker build -t "$CI_IMAGE_TAG" "$ROOT_DIR/go-app"
  pass "Docker image built: ${CI_IMAGE_TAG}"
}

cmd_e2e() {
  require_docker
  log "Running containerized full-stack E2E smoke test + ledger-cli"
  CI_IMAGE_TAG="$CI_IMAGE_TAG" "$ROOT_DIR/scripts/e2e.sh"
  pass "Containerized E2E smoke test passed"
}

cmd_security() {
  require_docker
  log "Running govulncheck + Trivy triple scan (fs, config, image)"

  echo "--- govulncheck (go-app & cli) ---"
  if command -v govulncheck >/dev/null 2>&1; then
    (cd "$ROOT_DIR/go-app" && govulncheck ./...)
    (cd "$ROOT_DIR/cli" && govulncheck ./...)
  else
    local go_mod_cache
    go_mod_cache="$(go env GOMODCACHE 2>/dev/null || echo /tmp/go-mod-cache)"
    mkdir -p "$go_mod_cache"
    docker run --rm \
      -v "$ROOT_DIR:/workspace:ro" \
      -v "$go_mod_cache:/go/pkg/mod" \
      -w /workspace \
      "$GOLANG_IMAGE" sh -c '
        set -e
        go install golang.org/x/vuln/cmd/govulncheck@latest
        cd /workspace/go-app && govulncheck ./...
        cd /workspace/cli && govulncheck ./...
      '
  fi

  echo "--- Trivy filesystem scan (vulns, secrets, misconfig) ---"
  docker run --rm \
    -v "$ROOT_DIR:/workspace:ro" \
    -v "$TRIVY_CACHE_DIR:/root/.cache/" \
    "$TRIVY_IMAGE" fs \
    --scanners vuln,secret,misconfig \
    --severity "$TRIVY_SEVERITY" \
    --exit-code 1 \
    --ignorefile /workspace/.trivyignore \
    /workspace

  echo "--- Trivy IaC config scan (tofu/) ---"
  docker run --rm \
    -v "$ROOT_DIR:/workspace:ro" \
    -v "$TRIVY_CACHE_DIR:/root/.cache/" \
    "$TRIVY_IMAGE" config \
    --severity "$TRIVY_SEVERITY" \
    --exit-code 1 \
    --ignorefile /workspace/.trivyignore \
    /workspace/tofu

  if ! docker image inspect "$CI_IMAGE_TAG" >/dev/null 2>&1; then
    cmd_docker
  fi

  echo "--- Trivy container image scan (${CI_IMAGE_TAG}) ---"
  docker run --rm \
    -v /var/run/docker.sock:/var/run/docker.sock \
    -v "$ROOT_DIR/.trivyignore:/root/.trivyignore:ro" \
    -v "$TRIVY_CACHE_DIR:/root/.cache/" \
    "$TRIVY_IMAGE" image \
    --severity "$TRIVY_SEVERITY" \
    --exit-code 1 \
    --ignore-unfixed \
    --ignorefile /root/.trivyignore \
    "$CI_IMAGE_TAG"

  echo "--- Generating CycloneDX SBOM (${CI_IMAGE_TAG}) ---"
  docker run --rm \
    -v /var/run/docker.sock:/var/run/docker.sock \
    -v /tmp:/out \
    -v "$TRIVY_CACHE_DIR:/root/.cache/" \
    "$TRIVY_IMAGE" image \
    --format cyclonedx \
    --output /out/ledger-grievance-sbom.cdx.json \
    "$CI_IMAGE_TAG"
  python3 -m json.tool /tmp/ledger-grievance-sbom.cdx.json >/dev/null
  echo "Generated valid CycloneDX SBOM: /tmp/ledger-grievance-sbom.cdx.json"

  pass "Security scans (govulncheck + Trivy fs/config/image + CycloneDX SBOM) passed"
}

cmd_iac() {
  require_docker
  log "Validating OpenTofu configuration (fmt -check, init, validate)"
  docker run --rm \
    -v "$ROOT_DIR:/workspace" \
    -w /workspace/tofu \
    "$OPENTOFU_IMAGE" fmt -check -recursive

  docker run --rm \
    -v "$ROOT_DIR:/workspace" \
    -w /workspace/tofu \
    "$OPENTOFU_IMAGE" init -backend=false -input=false

  docker run --rm \
    -v "$ROOT_DIR:/workspace" \
    -w /workspace/tofu \
    "$OPENTOFU_IMAGE" validate

  pass "OpenTofu validation passed"
}

cmd_all() {
  local stages=(hygiene lint unit integration fuzz bench docker e2e iac security)
  local results=()
  local failed=0

  for stage in "${stages[@]}"; do
    if "cmd_${stage}"; then
      results+=("PASS  $stage")
    else
      results+=("FAIL  $stage")
      failed=1
      break
    fi
  done

  printf "\n========================================\n"
  printf " Local CI Summary\n"
  printf "========================================\n"
  for r in "${results[@]}"; do
    printf "  %s\n" "$r"
  done
  printf "========================================\n"

  return "$failed"
}

usage() {
  cat <<EOF
Usage: scripts/ci.sh <command>

Commands:
  pull         Pull all pinned CI Docker images
  hygiene      Verify go.mod, docker-compose, JSON, prometheus.yml, and GitHub workflows
  lint         Run golangci-lint (v2) on go-app & cli + hadolint on Dockerfile
  unit         Build all binaries, run -short -race unit tests, enforce coverage gate
  integration  Run Testcontainers MariaDB integration + migration Up/Down/Up tests
  fuzz         Run Go fuzz targets (${FUZZ_TIME} each)
  bench        Run benchmark smoke suite
  docker       Build production API Docker image (${CI_IMAGE_TAG})
  e2e          Run containerized full-stack E2E smoke test + compiled ledger-cli
  iac          Run OpenTofu fmt -check, init -backend=false, and validate
  security     Run govulncheck + Trivy (fs, config, image) + CycloneDX SBOM
  all          Run the full Tier 2 CI pipeline locally
EOF
}

case "${1:-all}" in
  pull)        cmd_pull ;;
  hygiene)     cmd_hygiene ;;
  lint)        cmd_lint ;;
  unit)        cmd_unit ;;
  integration) cmd_integration ;;
  fuzz)        cmd_fuzz ;;
  bench)       cmd_bench ;;
  docker)      cmd_docker ;;
  e2e)         cmd_e2e ;;
  iac)         cmd_iac ;;
  security)    cmd_security ;;
  all)         cmd_all ;;
  -h|--help|help) usage ;;
  *) usage; exit 2 ;;
esac
