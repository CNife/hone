set shell := ["bash", "-euo", "pipefail", "-c"]

build:
	go build -o bin/hone ./cmd/hone

install: build
	install -Dm755 bin/hone ~/.local/bin/hone

check-fast:
	test -z "$(gofmt -l .)"
	go vet ./...

check-full: check-fast
	go test -race ./...
	go build ./...
