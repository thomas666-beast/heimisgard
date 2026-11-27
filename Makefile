VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
MODULE  := github.com/thomas666-beast/heimisgard
LDFLAGS := -s -w -X $(MODULE)/internal/version.Version=$(VERSION)

.PHONY: fmt vet test test-js build crosscheck release audit demo demo-private demo-stop

fmt:
	gofmt -l -w .

vet:
	go vet ./...

test:
	go test -race -count=1 ./...

test-js:
	node --test "frontend-tests/*.test.js"

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/heimisgard-relay ./cmd/relay
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/heimisgard-node ./cmd/node
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/hmg ./cmd/hmg

crosscheck:
	./scripts/crosscheck.sh

release:
	VERSION=$(VERSION) ./scripts/release.sh

audit:
	go mod verify
	go vet ./...
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...
	go test -race -count=1 ./...

demo:
	./scripts/demo.sh open

demo-private:
	./scripts/demo.sh private

demo-stop:
	./scripts/demo.sh stop
