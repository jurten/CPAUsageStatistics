GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
PLUGIN_ID := cpa-usage-statistics
DIST_DIR := $(CURDIR)/dist/$(GOOS)/$(GOARCH)

ifeq ($(GOOS),darwin)
PLUGIN_EXT := dylib
else ifeq ($(GOOS),windows)
PLUGIN_EXT := dll
else
PLUGIN_EXT := so
endif

PLUGIN := $(DIST_DIR)/$(PLUGIN_ID).$(PLUGIN_EXT)
HEADER := $(DIST_DIR)/$(PLUGIN_ID).h

.PHONY: all build test race abi-smoke verify preview clean

all: verify

build:
	mkdir -p "$(DIST_DIR)"
	go build -trimpath -buildmode=c-shared -o "$(PLUGIN)" .
	rm -f "$(HEADER)"

test:
	go test ./...

race:
	go test -race ./...

abi-smoke: build
ifeq ($(GOOS),windows)
	@echo "ABI smoke test currently supports macOS/Linux/FreeBSD hosts"
else
	$(CC) -Wall -Wextra -Werror -o "$(DIST_DIR)/abi-smoke" scripts/abi-smoke.c $(if $(filter linux freebsd,$(GOOS)),-ldl,)
	"$(DIST_DIR)/abi-smoke" "$(PLUGIN)"
endif

verify: test abi-smoke

preview:
	go run ./cmd/preview

clean:
	rm -rf "$(CURDIR)/dist"
