# envpin developer targets. Needs GNU make; on Windows run the commands from the
# recipes directly in PowerShell (see docs/architecture.md, "Dev environment").

# Version must stay semver (client/server compatibility parses it): a tag at HEAD with the
# leading v stripped (what GoReleaser uses), otherwise 1.0.0-dev+<shortsha>.
# (not 0.0.0: that is older than version.MinCLI and shows up as INCOMPATIBLE.)
SHORTSHA := $(shell git rev-parse --short HEAD 2>/dev/null || echo unknown)
TAG      := $(shell git describe --tags --exact-match --match 'v[0-9]*' 2>/dev/null)
VERSION  ?= $(if $(TAG),$(patsubst v%,%,$(TAG)),1.0.0-dev+$(SHORTSHA))
COMMIT  ?= $(SHORTSHA)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GOVULNCHECK_VERSION ?= v1.10.0
PKG      = github.com/kernelv5/envpin/internal/version
LDFLAGS  = -s -w -X $(PKG).Version=$(VERSION) -X $(PKG).Commit=$(COMMIT) -X $(PKG).Date=$(DATE)

.PHONY: build test race lint vuln snapshot clean

## build: build ./ep with version information
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o ep ./cmd/ep

## test: go vet and unit tests
test:
	go vet ./...
	go test ./...

## race: tests with the race detector (needs cgo and a C compiler)
race:
	go test -race ./...

## lint: golangci-lint (install: https://golangci-lint.run/welcome/install/)
lint:
	golangci-lint run ./...

## vuln: govulncheck on all packages (pinned, fetched on demand, not a module dependency)
vuln:
	go run golang.org/x/vuln/cmd/govulncheck@$(GOVULNCHECK_VERSION) ./...

## snapshot: local GoReleaser build, no signing and no publishing, output in dist/
snapshot:
	goreleaser release --snapshot --clean --skip=sign,publish

clean:
	rm -rf dist ep ep.exe
