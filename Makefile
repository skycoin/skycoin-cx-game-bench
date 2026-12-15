GO ?= go
BUILD = build

.PHONY: help tools site-tools site serve check vet test

help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' Makefile | awk -F':.*## ' '{printf "%-8s %s\n", $$1, $$2}'

tools: ## Build cx, backendstore, cx.wasm and gamebench into build/
	mkdir -p $(BUILD)
	CGO_ENABLED=0 $(GO) build -o $(BUILD)/cx github.com/skycoin/skycoin-cx
	CGO_ENABLED=0 $(GO) build -o $(BUILD)/backendstore github.com/skycoin/skycoin-cx-agents/microagents-cx.tools
	GOOS=js GOARCH=wasm $(GO) build -tags cxfx -o $(BUILD)/cx.wasm ./cmd/cx
	CGO_ENABLED=0 $(GO) build -o $(BUILD)/gamebench ./cmd/gamebench
	cp "$$($(GO) env GOROOT)/lib/wasm/wasm_exec.js" "$$($(GO) env GOROOT)/lib/wasm/wasm_exec_node.js" $(BUILD)/

site-tools: ## Build only what the gallery and the checks need, cx.wasm and gamebench
	mkdir -p $(BUILD)
	GOOS=js GOARCH=wasm $(GO) build -tags cxfx -o $(BUILD)/cx.wasm ./cmd/cx
	CGO_ENABLED=0 $(GO) build -o $(BUILD)/gamebench ./cmd/gamebench
	cp "$$($(GO) env GOROOT)/lib/wasm/wasm_exec.js" "$$($(GO) env GOROOT)/lib/wasm/wasm_exec_node.js" $(BUILD)/

site: ## Write the gallery from runs/ into _site
	$(BUILD)/gamebench site -out _site

serve: ## Serve _site on http://127.0.0.1:8080 to play the games
	$(BUILD)/gamebench serve -site _site -listen 127.0.0.1:8080

check: vet test ## go vet and go test

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...
