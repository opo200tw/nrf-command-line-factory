# nRF Factory build / package / release helpers.
# Pure-Go, no cgo. See tickets/build-01, build-02, package-02.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

PKG     := ./cmd/nrf-factory
DIST    := dist
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(DATE)
GOBUILD := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"

sha256_of = $(firstword $(shell ( command -v sha256sum >/dev/null 2>&1 && sha256sum $(1) || shasum -a 256 $(1) ) 2>/dev/null))
NRFUTIL_SHA256_WIN = $(call sha256_of,3rd/nrfutil.exe)
NRFUTIL_SHA256_MAC = $(call sha256_of,3rd/nrfutil)
GOBUILD_WIN     = CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS) -X main.bundledNRFUtilSHA256=$(NRFUTIL_SHA256_WIN)"
GOBUILD_WIN_GUI = CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS) -X main.bundledNRFUtilSHA256=$(NRFUTIL_SHA256_WIN) -H windowsgui"
GOBUILD_MAC     = CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS) -X main.bundledNRFUtilSHA256=$(NRFUTIL_SHA256_MAC)"

BIN_WIN         := nrf-factory-windows-amd64.exe
BIN_WIN_CONSOLE := nrf-factory-windows-amd64-console.exe
BIN_MAC_ARM     := nrf-factory-darwin-arm64

.PHONY: all fmt vet test check-3rd build dist check-subsystem package clean

all: test build

fmt:
	go fmt ./...

vet:
	go vet ./...

test:
	go test ./...

check-3rd:
	go test -count=1 ./tools/thirdparty/

# Build for the host OS/arch into dist/.
build:
	mkdir -p $(DIST)
	$(GOBUILD) -o $(DIST)/nrf-factory $(PKG)

# Cross-compile every release target into dist/. Each binary embeds the SHA-256
# of the 3rd/ nrfutil shipped beside it; an empty hash would silently produce a
# release that accepts any bundled copy, so the build stops instead.
# The linker silently ignores -X for a symbol that does not exist, so after
# building, each binary must be shown to contain its hash.
dist:
	@test -n "$(NRFUTIL_SHA256_WIN)" || { echo "cannot hash 3rd/nrfutil.exe" >&2; exit 1; }
	@test -n "$(NRFUTIL_SHA256_MAC)" || { echo "cannot hash 3rd/nrfutil" >&2; exit 1; }
	mkdir -p $(DIST)
	GOOS=windows GOARCH=amd64 $(GOBUILD_WIN_GUI) -o $(DIST)/$(BIN_WIN) $(PKG)
	GOOS=windows GOARCH=amd64 $(GOBUILD_WIN) -o $(DIST)/$(BIN_WIN_CONSOLE) $(PKG)
	GOOS=darwin  GOARCH=arm64 $(GOBUILD_MAC) -o $(DIST)/$(BIN_MAC_ARM) $(PKG)
	@LC_ALL=C grep -aq "$(NRFUTIL_SHA256_WIN)" $(DIST)/$(BIN_WIN) || { echo "$(DIST)/$(BIN_WIN) does not contain the 3rd/nrfutil.exe hash" >&2; exit 1; }
	@LC_ALL=C grep -aq "$(NRFUTIL_SHA256_WIN)" $(DIST)/$(BIN_WIN_CONSOLE) || { echo "$(DIST)/$(BIN_WIN_CONSOLE) does not contain the 3rd/nrfutil.exe hash" >&2; exit 1; }
	@LC_ALL=C grep -aq "$(NRFUTIL_SHA256_MAC)" $(DIST)/$(BIN_MAC_ARM) || { echo "$(DIST)/$(BIN_MAC_ARM) does not contain the 3rd/nrfutil hash" >&2; exit 1; }

# Checks what is already in dist/, without rebuilding: run it after make dist or
# make package, so CI and the release check the binaries they actually ship.
check-subsystem:
	go run ./tools/pesubsystem $(DIST)/$(BIN_WIN)=gui $(DIST)/$(BIN_WIN_CONSOLE)=console

# Zip each platform, then write SHA256SUMS. Paths are kept repo-relative so the
# extracted zip mirrors the dev tree exactly (binary under dist/, the nrfutil
# executable (launcher), that platform's core and device package files, and
# MANIFEST.json and NOTICE under 3rd/, docs at the root) — debug and release
# layouts are identical on both OSes.
package: check-3rd dist
	rm -f $(DIST)/*.zip $(DIST)/SHA256SUMS
	zip -q $(DIST)/nrf-factory-$(VERSION)-windows-amd64.zip $(DIST)/$(BIN_WIN) $(DIST)/$(BIN_WIN_CONSOLE) 3rd/nrfutil.exe 3rd/nrfutil-x86_64-pc-windows-msvc-8.2.0.tar.gz 3rd/nrfutil-device-x86_64-pc-windows-msvc-2.19.4.tar.gz 3rd/NOTICE 3rd/MANIFEST.json CHANGELOG.md docs/INSTALL-AND-RUN.md docs/PROJECT-PROFILES.md examples/project.example.json examples/project.identity.example.json
	zip -q $(DIST)/nrf-factory-$(VERSION)-darwin-arm64.zip  $(DIST)/$(BIN_MAC_ARM) 3rd/nrfutil 3rd/nrfutil-aarch64-apple-darwin-8.2.0.tar.gz 3rd/nrfutil-device-aarch64-apple-darwin-2.19.4.tar.gz 3rd/NOTICE 3rd/MANIFEST.json CHANGELOG.md docs/INSTALL-AND-RUN.md docs/PROJECT-PROFILES.md examples/project.example.json examples/project.identity.example.json
	cd $(DIST) && ( command -v sha256sum >/dev/null 2>&1 && sha256sum *.zip || shasum -a 256 *.zip ) > SHA256SUMS
	@echo "packaged $(VERSION) into $(DIST)/"

clean:
	rm -rf $(DIST)
