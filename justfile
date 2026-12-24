set shell := ["bash", "-euo", "pipefail", "-c"]

fmt-check:
	test -z "$(gofmt -l .)"

vet:
	go vet ./...

lint:
	golangci-lint run ./...

test:
	go test -race ./...

build:
	go build -o bin/hone ./cmd/hone

build-all:
	go build ./...

install: build
	install -Dm755 bin/hone ~/.local/bin/hone

vuln:
	govulncheck ./...

check-fast: fmt-check vet

check-full: check-fast lint test build-all

check-version tag:
	@version="$(jq -r '.version' mygo.json)" && test "{{tag}}" = "v${version}" || (echo "tag {{tag}} != v${version}" >&2; exit 1)
