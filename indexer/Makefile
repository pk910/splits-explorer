PROTO_DIR := ../proto
PROTO_FILES := $(wildcard $(PROTO_DIR)/spx/v1/*.proto) $(wildcard $(PROTO_DIR)/splits/v1/*.proto)

.PHONY: build test lint check-deps proto fuzz clean

# splits-indexer is the running indexer; splits-import is the one-time dump
# tooling (import, verify dump, golden files) and is not deployed.
build:
	go build -o bin/splits-indexer ./cmd/splits-indexer
	go build -o bin/splits-import ./cmd/splits-import

test:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run ./...

# Fails if the indexer binary depends on the dump tooling.
check-deps:
	@! go list -deps ./cmd/splits-indexer | grep -q '/indexer/dump' || \
		(echo 'splits-indexer depends on indexer/dump' >&2; exit 1)

# Regenerates the Go code of the schemas under ../proto (shared with the web client). Needs protoc and protoc-gen-go on PATH.
proto:
	protoc --proto_path=$(PROTO_DIR) \
		--go_out=. --go_opt=module=github.com/pk910/splits-explorer/indexer \
		$(PROTO_FILES)

fuzz:
	go test ./spx -run=^$$ -fuzz=FuzzReader -fuzztime=30s

clean:
	rm -rf bin
