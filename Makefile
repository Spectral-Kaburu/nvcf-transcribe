BINARIES := transcribe speak
PREFIX ?= $(HOME)/.local

.PHONY: all build install uninstall vet fmt proto test clean

all: build

build:
	for b in $(BINARIES); do go build -o $$b ./cmd/$$b; done

install: build
	for b in $(BINARIES); do install -Dm755 $$b $(PREFIX)/bin/$$b; done

uninstall:
	for b in $(BINARIES); do rm -f $(PREFIX)/bin/$$b; done

vet:
	go vet ./...

fmt:
	gofmt -w .

proto:
	# Regenerate gRPC stubs from the repo's Riva protos (requires protoc,
	# protoc-gen-go, protoc-gen-go-grpc on PATH). Run from go/.
	cd ../common && protoc -I . \
		--go_out=paths=source_relative:../go/internal/riva \
		--go-grpc_out=paths=source_relative:../go/internal/riva \
		riva/proto/riva_asr.proto \
		riva/proto/riva_audio.proto \
		riva/proto/riva_common.proto \
		riva/proto/riva_tts.proto
	# protoc nests output under the proto path; flatten it and fix the package.
	mv ../go/internal/riva/riva/proto/*.go ../go/internal/riva/
	rmdir ../go/internal/riva/riva/proto ../go/internal/riva/riva
	sed -i 's/^package riva_speech$$/package riva/' ../go/internal/riva/*.pb.go

test:
	go test ./...

clean:
	rm -f $(BINARY)