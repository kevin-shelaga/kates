.PHONY: build install test lint screenshots

build:
	go build -ldflags "-X github.com/kevin-shelaga/kates/internal/version.Version=$(shell git describe --tags --always --dirty)" -o bin/kates ./cmd/kates

install: build
	mkdir -p $(HOME)/.local/bin
	cp bin/kates $(HOME)/.local/bin/kates

test:
	go test ./...

lint:
	go vet ./...

screenshots:
	go run ./hack/shots
