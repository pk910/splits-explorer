BINARY := bin/splits-indexer
PROTO_DIR := ../proto
PROTO_FILES := $(wildcard $(PROTO_DIR)/spx/v1/*.proto)

.PHONY: build test lint proto fuzz clean

build:
	go build -o $(BINARY) ./cmd/splits-indexer

test:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run ./...

# Regenerates spxpb/ from ../proto/spx/v1 (the schema is shared with the web client). Needs protoc and protoc-gen-go on PATH.
proto:
	protoc --proto_path=$(PROTO_DIR) \
		--go_out=. --go_opt=module=github.com/pk910/splits-explorer/indexer \
		$(PROTO_FILES)

fuzz:
	go test ./spx -run=^$$ -fuzz=FuzzReader -fuzztime=30s

clean:
	rm -rf bin
