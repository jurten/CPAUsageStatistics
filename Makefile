GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
DOCKER ?= docker
LINUX_BUILD_IMAGE ?= golang:1.26-bookworm
HOST_UID := $(shell id -u)
HOST_GID := $(shell id -g)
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

.PHONY: all build test race abi-smoke verify preview linux linux-amd64 linux-arm64 docker-linux clean

all: verify

build:
	mkdir -p "$(DIST_DIR)"
	go build -trimpath -buildmode=c-shared -o "$(PLUGIN)" ./cmd/cpa-usage-statistics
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

linux: linux-amd64 linux-arm64

linux-amd64:
	$(MAKE) docker-linux GOARCH=amd64

linux-arm64:
	$(MAKE) docker-linux GOARCH=arm64

docker-linux:
	$(DOCKER) run --rm --platform "linux/$(GOARCH)" \
		--user "$(HOST_UID):$(HOST_GID)" \
		-e GOCACHE=/tmp/cpa-usage-go-cache \
		-e GOMODCACHE=/tmp/cpa-usage-go-mod \
		-v "$(CURDIR):/src" \
		-w /src \
		"$(LINUX_BUILD_IMAGE)" \
		sh -ec 'GOOS=linux GOARCH="$(GOARCH)" CGO_ENABLED=1 make verify'

clean:
	rm -rf "$(CURDIR)/dist"
