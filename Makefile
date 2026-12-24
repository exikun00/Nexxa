.PHONY: build-web build test test-go test-web test-brand test-e2e icons docker-build dev-backend dev-web clean

VERSION ?= v1.0.1
BINARY  := bin/nexxa

icons:
	node scripts/generate-icons.mjs
	node scripts/verify-brand-and-themes.mjs

build-web:
	cd web && npm run build
	mkdir -p internal/embedfs/dist
	find internal/embedfs/dist -mindepth 1 ! -name '.gitkeep' -delete
	cp -a web/dist/. internal/embedfs/dist/

build: build-web
	mkdir -p bin
	CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=$(VERSION)" -o $(BINARY) ./cmd/nexxa

test-go:
	go test -v -race ./internal/...

test-web:
	cd web && npm run typecheck && npm test -- --run

test-brand:
	node scripts/verify-brand-and-themes.mjs

test: test-go test-web test-brand

test-e2e: build
	go test -v -count=1 ./tests/e2e/...

docker-build:
	docker build -t nexxa:local .

dev-backend:
	go run ./cmd/nexxa --host 127.0.0.1 --port 8080 --data-dir ./data --cors-origins http://localhost:5173

dev-web:
	cd web && npm run dev

clean:
	rm -f $(BINARY)
	find internal/embedfs/dist -mindepth 1 ! -name '.gitkeep' -delete 2>/dev/null || true
