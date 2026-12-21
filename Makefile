VERSION ?= $(shell git describe --tags --always 2>/dev/null | sed 's/^v//' || echo dev)

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/gym ./cmd/gym

test:
	go vet ./...
	go test ./...

dist:
	sh scripts/dist.sh $(VERSION)

demo: build
	python3 scripts/demo/demo.py

.PHONY: build test dist demo
