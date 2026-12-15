BINARIES := transcribe speak boost groq-transcribe groq-speak
PREFIX ?= $(HOME)/.local

# Riva stubs are generated from the protos in the third_party/riva-proto submodule
# (https://github.com/nvidia-riva/common). It is not vendored; the submodule must be
# initialized. Override if your layout puts it somewhere else.
COMMON_DIR ?= third_party/riva-proto
RIVA_PROTO_DIR := $(COMMON_DIR)/riva/proto
# Only the protos this client actually uses; riva/proto also carries health,
# nlp and nmt, which we deliberately do not generate.
RIVA_PROTOS := riva_asr.proto \
	riva_audio.proto \
	riva_common.proto \
	riva_tts.proto
RIVA_GO_DIR := internal/riva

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
	@# Regenerate gRPC stubs from the Riva protos in the third_party/riva-proto submodule.
	@# Run from go/.
	@#
	@# Requires: protoc, protoc-gen-go, protoc-gen-go-grpc on PATH:
	@#   protoc  https://github.com/protocolbuffers/protobuf/releases (or apt install protobuf-compiler)
	@#   go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
	@#   go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
	@for tool in protoc protoc-gen-go protoc-gen-go-grpc; do \
		if ! command -v $$tool >/dev/null 2>&1; then \
			echo "[proto] ERROR: '$$tool' not found on PATH." >&2; \
			echo "[proto] Install it first - see the recipe's comment block in this Makefile." >&2; \
			exit 1; \
		fi; \
	done
	@if [ ! -f "$(COMMON_DIR)/Makefile" ]; then \
		echo "[proto] ERROR: Riva protos not found at $(RIVA_PROTO_DIR)." >&2; \
		echo "" >&2; \
		echo "The generated stubs in $(RIVA_GO_DIR)/ are built from the Riva protos repo:" >&2; \
		echo "  https://github.com/nvidia-riva/common" >&2; \
		echo "" >&2; \
		echo "Initialize the submodule (this repo expects it at third_party/riva-proto):" >&2; \
		echo "  git submodule update --init --recursive" >&2; \
		echo "" >&2; \
		echo "Already cloned elsewhere? Point the Makefile at it:" >&2; \
		echo "  make proto COMMON_DIR=/absolute/path/to/common" >&2; \
		exit 1; \
	fi
	@set -e; missing=""; \
	for proto in $(RIVA_PROTOS); do \
		[ -f "$(RIVA_PROTO_DIR)/$$proto" ] || missing="$$missing $$proto"; \
	done; \
	if [ -n "$$missing" ]; then \
		echo "[proto] ERROR: $(RIVA_PROTO_DIR) is missing:$$missing" >&2; \
		exit 1; \
	fi
	@set -e; cd "$(COMMON_DIR)" && \
		protoc -I . \
			--go_out=paths=source_relative:$(CURDIR)/$(RIVA_GO_DIR) \
			--go-grpc_out=paths=source_relative:$(CURDIR)/$(RIVA_GO_DIR) \
			$(foreach p,$(RIVA_PROTOS),riva/proto/$(p))
	@# protoc nests output under the proto path; flatten it and fix the package.
	@set -e; mv $(RIVA_GO_DIR)/riva/proto/*.go $(RIVA_GO_DIR)/; \
		rmdir $(RIVA_GO_DIR)/riva/proto $(RIVA_GO_DIR)/riva; \
		sed -i 's/^package riva_speech$$/package riva/' $(RIVA_GO_DIR)/*.pb.go; \
		echo "[proto] generated: $$(ls $(RIVA_GO_DIR)/*.pb.go)"

test:
	go test ./...
clean:
	rm -f $(BINARIES)