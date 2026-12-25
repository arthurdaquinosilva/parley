BINARY  := parley
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
FUZZTIME ?= 30s

.PHONY: build run check test race fuzz lint dist clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/parley

run: build
	./bin/$(BINARY)

check: ## gofmt + vet (macOS and Linux) + tests
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	GOOS=linux go vet ./...
	GOOS=darwin go vet ./...
	go test ./...

test:
	go test ./...

race: ## tests with the race detector
	go test -race ./...

lint: ## staticcheck
	staticcheck ./...

fuzz: ## run every fuzz target for FUZZTIME each (default 30s)
	@for pkg in $$(go list ./...); do \
		for t in $$(go test -list '^Fuzz' $$pkg | grep '^Fuzz'); do \
			echo "== $$pkg $$t"; go test $$pkg -run '^$$' -fuzz "^$$t\$$" -fuzztime $(FUZZTIME) -fuzzminimizetime 2s || exit 1; \
		done; \
	done

dist: ## release binaries: static Linux and macOS, amd64 and arm64, with their checksums
	rm -rf dist && mkdir -p dist
	@for os in linux darwin; do for arch in amd64 arm64; do \
		echo "dist/$(BINARY)-$$os-$$arch"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/$(BINARY)-$$os-$$arch ./cmd/parley || exit 1; \
	done; done
	cd dist && shasum -a 256 $(BINARY)-* > SHA256SUMS
	@ls -lh dist

clean:
	rm -rf bin dist
