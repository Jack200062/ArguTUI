VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.Version=$(VERSION) -X main.BuildDate=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

.PHONY: build test perf demo lint
build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/argutui ./cmd/argocd-tui
test:
	go test -race -short ./...
perf:
	go test -count=1 -run Perf -v ./internal/perf ./internal/ui
lint:
	gofmt -l . && go vet ./...
# Run ArguTUI against an in-memory fake Argo CD with 2000 apps.
demo: build
	go run ./cmd/fakeargocd -apps 2000 -token demo & \
	sleep 2; ARGOCD_SERVER=http://127.0.0.1:8088 ARGOCD_AUTH_TOKEN=demo ./bin/argutui -c env; kill %1
