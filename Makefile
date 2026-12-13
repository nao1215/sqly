.PHONY: build test test-e2e coverage smoke demo themes clean vet fmt chkfmt website website-serve bench bench-compare bench-docs

APP         = sqly
VERSION     = $(shell git describe --tags --abbrev=0)
GO          = go
GO_BUILD    = $(GO) build
GO_FORMAT   = $(GO) fmt
GOFMT       = gofmt
GO_LIST     = $(GO) list
GO_TEST     = $(GO) test
GO_TOOL     = $(GO) tool
GO_VET      = $(GO) vet
GO_DEP      = $(GO) mod
GO_INSTALL  = $(GO) install
GOOS        = ""
GOARCH      = ""
GO_PKGROOT  = ./...
GO_PACKAGES = $(shell $(GO_LIST) $(GO_PKGROOT))
GO_LDFLAGS  = -ldflags '-X github.com/nao1215/sqly/config.Version=${VERSION}'

build:  ## Build binary
	env GO111MODULE=on CGO_ENABLED=0 GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO_BUILD) $(GO_LDFLAGS) -o $(APP) main.go

clean: ## Clean project
	-rm -rf $(APP) cover.* coverage.out .coverage

test: ## Start test
	env GOOS=$(GOOS) $(GO_TEST) -cover $(GO_PKGROOT) -coverpkg=./... -coverprofile=cover.out
	$(GO_TOOL) cover -html=cover.out -o cover.html

test-e2e: ## Run atago end-to-end tests in a hermetic temp-backed sandbox (requires atago)
	sh scripts/run_e2e.sh

coverage: ## Combine unit + self-hosted E2E coverage into coverage.out / cover.html (uses a `go build -cover` sqly; scratch under .coverage/)
	sh scripts/coverage.sh

website: ## Build the documentation website into website/public (requires hugo)
	cd website && hugo --gc --minify --cleanDestinationDir

website-serve: ## Serve the documentation website locally with live reload (requires hugo)
	cd website && hugo server

themes: ## Render one screenshot per shell theme into doc/img/themes (requires vhs, ttyd, ffmpeg)
	sh scripts/render_themes.sh

demo: build ## Render README demo GIFs from doc/vhs/*.tape (requires vhs, ttyd, ffmpeg)
	for tape in doc/vhs/*.tape; do vhs "$$tape"; done

bench: ## Measure sqly with the himorime suite in bench/ (requires himorime on PATH)
	himorime run bench

bench-compare: ## Compare main with the working tree on the himorime suite (BASE=main)
	himorime compare --against $${BASE:-main} bench

bench-docs: ## Measure sqly against trdsql, csvq, textql and DuckDB into website/data/benchmark.json, which the Benchmark page renders
	himorime run --format json --output website/data/benchmark.json bench/compare

smoke: ## Run Go binary smoke tests (portable; runs on Linux, macOS, Windows)
	go test -tags smoke ./e2e/...

changelog: ## Generate changelog
	ghch --all --format markdown > CHANGELOG.md

generate: ## Regenerate the gomock doubles declared by go:generate (requires mockgen)
	$(GO) generate ./...

tools: ## Install dependency tools 
	$(GO_INSTALL) github.com/Songmu/ghch/cmd/ghch@latest
	$(GO_INSTALL) github.com/charmbracelet/vhs@latest
	$(GO_INSTALL) github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
	$(GO_INSTALL) go.uber.org/mock/mockgen@latest
	$(GO_INSTALL) github.com/fe3dback/go-arch-lint@v1.19.0
	$(GO_INSTALL) github.com/nao1215/himorime@latest

lint: ## Lint code
	golangci-lint run --config .golangci.yml
	go-arch-lint check
	sh scripts/arch_lint_canary.sh

.DEFAULT_GOAL := help
help:  
	@grep -E '^[0-9a-zA-Z_-]+[[:blank:]]*:.*?## .*$$' $(MAKEFILE_LIST) | sort \
	| awk 'BEGIN {FS = ":.*?## "}; {printf "\033[1;32m%-15s\033[0m %s\n", $$1, $$2}'
