BACKEND_BIN := backend/bin/oracle-backend
VERSION ?= 0.1.0-dev

# Linux CI has no display: run Electron under a virtual X server.
ifeq ($(shell uname -s),Linux)
  ifeq ($(DISPLAY),)
    E2E_PREFIX := xvfb-run -a
  endif
endif

.PHONY: deps build build-backend build-app dev lint tidy-check coverage staticcheck vulncheck test test-integration test-e2e clean

deps:
	cd app && npm ci

build: build-backend build-app

build-backend:
	cd backend && go build -ldflags "-X main.version=$(VERSION)" -o bin/oracle-backend ./cmd/oracle-backend

build-app:
	cd app && npm run build

dev: build
	cd app && npx electron .

lint:
	@out="$$(gofmt -l backend)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	cd backend && go vet ./... && go vet -tags integration ./...
	cd app && npm run lint
	$(MAKE) tidy-check

# go.mod and go.sum must already be tidy.
tidy-check:
	cd backend && go mod tidy && git diff --exit-code -- go.mod $$(ls go.sum 2>/dev/null)

# internal/core must keep at least $(CORE_COVERAGE)% line coverage (CLAUDE.md, Testing).
CORE_COVERAGE ?= 80
coverage:
	cd backend && go test -coverprofile=core.cover ./internal/core/ >/dev/null
	@pct=$$(cd backend && go tool cover -func=core.cover | awk '/^total:/ {sub("%","",$$3); print $$3}'); \
	  rm -f backend/core.cover; \
	  echo "internal/core coverage: $$pct% (minimum $(CORE_COVERAGE)%)"; \
	  awk -v p="$$pct" -v m="$(CORE_COVERAGE)" 'BEGIN { exit (p+0 < m+0) }'

# Static analysis beyond go vet, and known vulnerabilities in Go dependencies.
# Both download their tool on first run.
staticcheck:
	cd backend && go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

vulncheck:
	cd backend && go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

STATICCHECK_VERSION ?= latest
GOVULNCHECK_VERSION ?= latest

test:
	cd backend && go test -race ./...
	cd app && npm test

test-integration:
	cd backend && go test -race -tags integration ./...

test-e2e: build-backend
	cd app && $(E2E_PREFIX) npm run test:e2e

clean:
	rm -rf backend/bin app/dist app/test-results app/playwright-report
