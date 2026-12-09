BACKEND_BIN := backend/bin/oracle-backend
VERSION ?= 0.1.0-dev

# Linux CI has no display: run Electron under a virtual X server.
ifeq ($(shell uname -s),Linux)
  ifeq ($(DISPLAY),)
    E2E_PREFIX := xvfb-run -a
  endif
endif

.PHONY: deps build build-backend build-app dev lint test test-integration test-e2e clean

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

test:
	cd backend && go test -race ./...
	cd app && npm test

test-integration:
	cd backend && go test -race -tags integration ./...

test-e2e: build-backend
	cd app && $(E2E_PREFIX) npm run test:e2e

clean:
	rm -rf backend/bin app/dist app/test-results app/playwright-report
